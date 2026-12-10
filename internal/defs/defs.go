// Package defs loads terralink.hcl, the project file that declares where
// Link definitions come from. It contains only definition sources (and the
// Terraform type prefix); runtime settings live in Terraform provider blocks.
package defs

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
)

// File names and defaults.
const (
	FileName       = "terralink.hcl"
	EnvConfig      = "TERRALINK_CONFIG"
	DefaultPrefix  = "terralink"
	DefaultTimeout = 30 * time.Second
	MaxTimeout     = 5 * time.Minute
	maxConfigBytes = 1 << 20
)

var (
	prefixPattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)
	linkIDPattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Config is a loaded terralink.hcl.
type Config struct {
	// Path is the absolute path of the file.
	Path string
	// Dir is the directory relative paths are resolved against.
	Dir string
	// Prefix is the Terraform type prefix, also the expected
	// required_providers local name.
	Prefix string
	// Links are sorted by ID.
	Links []*Link
}

// SourceKind distinguishes remote and local definition sources.
type SourceKind int

const (
	// SourceURL is an http(s) URL: a Link gateway, CDN or file host.
	SourceURL SourceKind = iota + 1
	// SourceFile is a local file, usually checked into the repository.
	SourceFile
)

// Link is one declared definition source.
type Link struct {
	ID string
	// Source is the value as written in terralink.hcl.
	Source string
	Kind   SourceKind
	// URL is set for SourceURL.
	URL *url.URL
	// FilePath is the absolute path for SourceFile.
	FilePath string
	// Digest is the optional pin ("sha256:<hex>").
	Digest  string
	Timeout time.Duration
	// CAFile is an absolute path to extra PEM trust roots.
	CAFile     string
	ServerName string
	// Range locates the block for diagnostics.
	Range hcl.Range

	headers hcl.Expression
	evalCtx *hcl.EvalContext
}

// Headers evaluates the schema-fetch headers. Evaluation is deferred until
// a fetch is actually needed, so a run served from the cache (or offline)
// does not require the credentials' environment variables to be set.
func (l *Link) Headers() (map[string]string, error) {
	if l.headers == nil {
		return nil, nil
	}
	v, diags := l.headers.Value(l.evalCtx)
	if diags.HasErrors() {
		return nil, fmt.Errorf("link %q headers: %s", l.ID, diags.Error())
	}
	if v.IsNull() {
		return nil, nil
	}
	if !v.Type().IsObjectType() && !v.Type().IsMapType() {
		return nil, fmt.Errorf("link %q headers: must be a map of strings", l.ID)
	}
	out := map[string]string{}
	for it := v.ElementIterator(); it.Next(); {
		k, ev := it.Element()
		if ev.IsNull() || !ev.Type().Equals(cty.String) || !ev.IsKnown() {
			return nil, fmt.Errorf("link %q headers: value of %q must be a string", l.ID, k.AsString())
		}
		name := http.CanonicalHeaderKey(k.AsString())
		if !validHeaderName(name) {
			return nil, fmt.Errorf("link %q headers: %q is not a valid HTTP header name", l.ID, k.AsString())
		}
		out[name] = ev.AsString()
	}
	return out, nil
}

// HasHeaders reports whether a headers attribute is set.
func (l *Link) HasHeaders() bool { return l.headers != nil }

func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// Discover locates terralink.hcl: $TERRALINK_CONFIG (relative paths are
// resolved against cwd), otherwise cwd/terralink.hcl. found is false when no
// file exists and TERRALINK_CONFIG is unset.
func Discover(getenv func(string) string, cwd string) (path string, found bool, err error) {
	if p := getenv(EnvConfig); p != "" {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		if _, err := os.Stat(p); err != nil {
			return "", false, fmt.Errorf("%s=%q: %w", EnvConfig, getenv(EnvConfig), err)
		}
		return filepath.Clean(p), true, nil
	}
	p := filepath.Join(cwd, FileName)
	if _, err := os.Stat(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	return p, true, nil
}

type fileSchema struct {
	Settings *settingsBlock `hcl:"terralink,block"`
	Links    []linkBlock    `hcl:"link,block"`
}

type settingsBlock struct {
	Version int     `hcl:"version"`
	Prefix  *string `hcl:"prefix,optional"`
}

type linkBlock struct {
	ID      string         `hcl:"id,label"`
	Source  string         `hcl:"source"`
	Digest  *string        `hcl:"digest,optional"`
	Headers hcl.Expression `hcl:"headers,optional"`
	Timeout *string        `hcl:"timeout,optional"`
	TLS     *tlsBlock      `hcl:"tls,block"`
	Remain  hcl.Body       `hcl:",remain"`
}

type tlsBlock struct {
	CAFile     *string `hcl:"ca_file,optional"`
	ServerName *string `hcl:"server_name,optional"`
}

// Load parses and validates a terralink.hcl file.
func Load(path string, getenv func(string) string) (*Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxConfigBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", abs, maxConfigBytes)
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	return Parse(src, abs, getenv)
}

// Parse parses terralink.hcl content; filename must be absolute.
func Parse(src []byte, filename string, getenv func(string) string) (*Config, error) {
	file, diags := hclsyntax.ParseConfig(src, filename, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, diagError(diags)
	}
	ctx := evalContext(getenv)
	var fs fileSchema
	if diags := gohcl.DecodeBody(file.Body, ctx, &fs); diags.HasErrors() {
		return nil, diagError(diags)
	}
	cfg := &Config{Path: filename, Dir: filepath.Dir(filename), Prefix: DefaultPrefix}
	var problems hcl.Diagnostics
	if fs.Settings != nil {
		if fs.Settings.Version != 1 {
			problems = append(problems, errDiag(nil, "Unsupported terralink.hcl version", fmt.Sprintf("version = %d is not supported; this provider understands version = 1.", fs.Settings.Version)))
		}
		if fs.Settings.Prefix != nil {
			cfg.Prefix = *fs.Settings.Prefix
			if !prefixPattern.MatchString(cfg.Prefix) {
				problems = append(problems, errDiag(nil, "Invalid prefix",
					fmt.Sprintf("prefix %q must match %s. It cannot contain underscores because Terraform infers the provider from the text before the first underscore of a resource type.", cfg.Prefix, prefixPattern)))
			}
		}
	}

	content, _, _ := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "link", LabelNames: []string{"id"}}}})
	ranges := map[string]hcl.Range{}
	for _, b := range content.Blocks {
		ranges[b.Labels[0]] = b.DefRange
	}

	seen := map[string]bool{}
	for _, lb := range fs.Links {
		rng := ranges[lb.ID]
		if attrs, _ := lb.Remain.JustAttributes(); len(attrs) > 0 {
			for name, a := range attrs {
				r := a.Range
				problems = append(problems, errDiag(&r, "Unsupported argument in link block",
					fmt.Sprintf("%q is not a terralink.hcl link argument. terralink.hcl only declares where definitions come from (source, digest, headers, timeout, tls); runtime settings such as endpoint and credentials belong in the Terraform provider block.", name)))
			}
			continue
		}
		if seen[lb.ID] {
			problems = append(problems, errDiag(&rng, "Duplicate link", fmt.Sprintf("link %q is declared more than once.", lb.ID)))
			continue
		}
		seen[lb.ID] = true
		l, ds := buildLink(cfg.Dir, lb, rng, ctx)
		problems = append(problems, ds...)
		if l != nil {
			cfg.Links = append(cfg.Links, l)
		}
	}
	if problems.HasErrors() {
		return nil, diagError(problems)
	}
	sort.Slice(cfg.Links, func(i, j int) bool { return cfg.Links[i].ID < cfg.Links[j].ID })
	return cfg, nil
}

func buildLink(dir string, lb linkBlock, rng hcl.Range, ctx *hcl.EvalContext) (*Link, hcl.Diagnostics) {
	var ds hcl.Diagnostics
	l := &Link{ID: lb.ID, Source: lb.Source, Timeout: DefaultTimeout, Range: rng, evalCtx: ctx}
	if !linkIDPattern.MatchString(lb.ID) {
		ds = append(ds, errDiag(&rng, "Invalid link id", fmt.Sprintf("link %q: ids must match %s (lowercase letters and digits, no underscores).", lb.ID, linkIDPattern)))
	}
	src := strings.TrimSpace(lb.Source)
	switch {
	case src == "":
		ds = append(ds, errDiag(&rng, "Empty source", fmt.Sprintf("link %q: source must not be empty.", lb.ID)))
	case strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "http://"):
		u, err := url.Parse(src)
		if err != nil || u.Host == "" {
			ds = append(ds, errDiag(&rng, "Invalid source URL", fmt.Sprintf("link %q: %q is not a valid URL.", lb.ID, src)))
			break
		}
		if u.User != nil {
			ds = append(ds, errDiag(&rng, "Credentials in source URL", fmt.Sprintf("link %q: do not embed credentials in the URL; use headers with env().", lb.ID)))
		}
		if u.Scheme == "http" && !IsLoopback(u.Hostname()) {
			ds = append(ds, errDiag(&rng, "Insecure source URL", fmt.Sprintf("link %q: plain http:// is only allowed for loopback hosts; use https://.", lb.ID)))
		}
		l.Kind, l.URL = SourceURL, u
	case strings.Contains(src, "://"):
		ds = append(ds, errDiag(&rng, "Unsupported source", fmt.Sprintf("link %q: %q uses an unsupported scheme; use https:// or a local file path.", lb.ID, src)))
	default:
		p := src
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		l.Kind, l.FilePath = SourceFile, filepath.Clean(p)
	}
	if lb.Digest != nil {
		l.Digest = *lb.Digest
		if !digestPattern.MatchString(l.Digest) {
			ds = append(ds, errDiag(&rng, "Invalid digest", fmt.Sprintf("link %q: digest must look like sha256:<64 lowercase hex characters>.", lb.ID)))
		}
	}
	if lb.Timeout != nil {
		d, err := time.ParseDuration(*lb.Timeout)
		if err != nil || d <= 0 || d > MaxTimeout {
			ds = append(ds, errDiag(&rng, "Invalid timeout", fmt.Sprintf("link %q: timeout must be a duration between 1s and %s.", lb.ID, MaxTimeout)))
		} else {
			l.Timeout = d
		}
	}
	if lb.TLS != nil {
		if lb.TLS.CAFile != nil {
			p := *lb.TLS.CAFile
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			l.CAFile = filepath.Clean(p)
		}
		if lb.TLS.ServerName != nil {
			l.ServerName = *lb.TLS.ServerName
		}
		if l.Kind == SourceFile {
			ds = append(ds, errDiag(&rng, "TLS settings on a file source", fmt.Sprintf("link %q: tls only applies to https sources.", lb.ID)))
		}
	}
	if lb.Headers != nil {
		if r := lb.Headers.Range(); r.Empty() || isNullStatic(lb.Headers) {
			// absent attribute
		} else {
			l.headers = lb.Headers
			if l.Kind == SourceFile {
				ds = append(ds, errDiag(&rng, "Headers on a file source", fmt.Sprintf("link %q: headers only apply to https sources.", lb.ID)))
			}
		}
	}
	return l, ds
}

func isNullStatic(e hcl.Expression) bool {
	if len(e.Variables()) > 0 {
		return false
	}
	if _, ok := e.(*hclsyntax.FunctionCallExpr); ok {
		return false
	}
	v, diags := e.Value(nil)
	return !diags.HasErrors() && v.IsNull()
}

// IsLoopback reports whether host is localhost or a loopback IP.
func IsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func evalContext(getenv func(string) string) *hcl.EvalContext {
	return &hcl.EvalContext{Functions: map[string]function.Function{
		"env": function.New(&function.Spec{
			Description: "Returns the value of an environment variable; fails if it is unset or empty.",
			Params:      []function.Parameter{{Name: "name", Type: cty.String}},
			Type:        function.StaticReturnType(cty.String),
			RefineResult: func(b *cty.RefinementBuilder) *cty.RefinementBuilder {
				return b.NotNull()
			},
			Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
				name := args[0].AsString()
				v := getenv(name)
				if v == "" {
					return cty.NilVal, fmt.Errorf("environment variable %s is not set", name)
				}
				return cty.StringVal(v), nil
			},
		}),
	}}
}

func errDiag(r *hcl.Range, summary, detail string) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: summary, Detail: detail, Subject: r}
}

// diagError renders HCL diagnostics without echoing source snippets, which
// could contain secrets.
func diagError(diags hcl.Diagnostics) error {
	var b strings.Builder
	for i, d := range diags {
		if d.Severity != hcl.DiagError {
			continue
		}
		if i > 0 {
			b.WriteString("\n")
		}
		if d.Subject != nil {
			fmt.Fprintf(&b, "%s:%d: ", d.Subject.Filename, d.Subject.Start.Line)
		}
		b.WriteString(d.Summary)
		if d.Detail != "" {
			b.WriteString(": " + d.Detail)
		}
	}
	return errors.New(b.String())
}
