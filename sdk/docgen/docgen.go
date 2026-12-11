// Package docgen renders Markdown reference pages for a Link from its
// definition: an index page, and one page per resource and data source,
// in the style of Terraform Registry provider documentation.
//
// The output is plain CommonMark that renders the same on GitHub and in
// VitePress. Text from the definition is escaped so that it cannot inject
// HTML or Vue template syntax; description_md and notes are rendered as
// Markdown but with "{{" neutralised.
package docgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// DefaultPrefix is the type prefix TerraLink uses when terralink.hcl sets
// none. Examples in definitions are written with it.
const DefaultPrefix = "tl"

// ContractAttribute is the computed attribute the provider adds to every
// resource.
const ContractAttribute = "terralink_contract"

// Options control rendering.
type Options struct {
	// Prefix is the project's type prefix (terralink.hcl "prefix"). Type
	// names and examples are rewritten to use it. Default DefaultPrefix.
	Prefix string
}

// Page is one rendered file. Path is relative and uses forward slashes:
// index.md, resources/<type>.md or data-sources/<type>.md.
type Page struct {
	Path    string
	Content []byte
}

var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\[\]]*$`)

var prefixRE = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)

// Render renders every page for a parsed definition.
func Render(p *schema.Parsed, opts Options) ([]Page, error) {
	d := p.Document
	if opts.Prefix == "" {
		opts.Prefix = DefaultPrefix
	}
	if !prefixRE.MatchString(opts.Prefix) {
		return nil, fmt.Errorf("prefix %q must match %s", opts.Prefix, prefixRE)
	}
	r := renderer{d: d, digest: p.Digest, prefix: opts.Prefix}
	pages := []Page{{Path: "index.md", Content: r.index()}}
	for _, id := range sortedKeys(d.Resources) {
		if res := d.Resources[id]; res.Removed == nil {
			pages = append(pages, Page{Path: "resources/" + id + ".md", Content: r.resource(id, res)})
		}
	}
	for _, id := range sortedKeys(d.DataSources) {
		pages = append(pages, Page{Path: "data-sources/" + id + ".md", Content: r.dataSource(id, d.DataSources[id])})
	}
	return pages, nil
}

type renderer struct {
	d      *schema.Document
	digest string
	prefix string
}

func (r renderer) typeName(id string) string { return r.prefix + "_" + r.d.Link.ID + "_" + id }

func (r renderer) index() []byte {
	var b bytes.Buffer
	l := r.d.Link
	fmt.Fprintf(&b, "# %s\n\n", text(l.Name))
	if l.Summary != "" {
		fmt.Fprintf(&b, "%s\n\n", text(l.Summary))
	}
	fmt.Fprintf(&b, "| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| Link ID | `%s` |\n", l.ID)
	fmt.Fprintf(&b, "| Version | %s |\n", text(l.Version))
	fmt.Fprintf(&b, "| Contract digest | `%s` |\n", r.digest)
	fmt.Fprintf(&b, "| Protocol | %s |\n", text(strings.Join(r.d.Protocol.Versions, ", ")))
	if l.Homepage != "" {
		fmt.Fprintf(&b, "| Homepage | <%s> |\n", urlText(l.Homepage))
	}
	if s := l.Support; s != nil {
		if s.URL != "" {
			fmt.Fprintf(&b, "| Support | <%s> |\n", urlText(s.URL))
		}
		if s.Contact != "" {
			fmt.Fprintf(&b, "| Contact | %s |\n", text(s.Contact))
		}
	}
	b.WriteString("\n")
	if l.DescriptionMD != "" {
		fmt.Fprintf(&b, "%s\n\n", md(l.DescriptionMD))
	}

	b.WriteString("## Setup\n\n")
	fmt.Fprintf(&b, "Declare where the definition comes from in `terralink.hcl`, then configure one provider block per server. The provider's local name must match the prefix (`%s`).\n\n", r.prefix)
	fmt.Fprintf(&b, "```hcl\n# terralink.hcl\nterralink {\n  version = 1\n  prefix  = %q\n}\n\nlink %q {\n  source = \"<schema URL or path>\"\n  digest = \"<pin the digest above for production>\"\n}\n```\n\n", r.prefix, l.ID)
	fmt.Fprintf(&b, "```hcl\nterraform {\n  required_providers {\n    %s = { source = \"aurimasniekis/terralink\" }\n  }\n}\n\nprovider %q {\n  link     = %q\n  endpoint = %q\n}\n```\n\n", r.prefix, r.prefix, l.ID, endpointHint(l.RuntimeHint))
	if l.AuthNotesMD != "" {
		fmt.Fprintf(&b, "### Authentication\n\n%s\n\n", md(l.AuthNotesMD))
	}

	if ids := live(r.d.Resources); len(ids) > 0 {
		b.WriteString("## Resources\n\n")
		for _, id := range ids {
			fmt.Fprintf(&b, "- [`%s`](resources/%s.md)%s\n", r.typeName(id), id, dash(r.d.Resources[id].Docs.Summary))
		}
		b.WriteString("\n")
	}
	if len(r.d.DataSources) > 0 {
		b.WriteString("## Data sources\n\n")
		for _, id := range sortedKeys(r.d.DataSources) {
			fmt.Fprintf(&b, "- [`%s`](data-sources/%s.md)%s\n", r.typeName(id), id, dash(r.d.DataSources[id].Docs.Summary))
		}
		b.WriteString("\n")
	}
	var removed []string
	for _, id := range sortedKeys(r.d.Resources) {
		if r.d.Resources[id].Removed != nil {
			removed = append(removed, id)
		}
	}
	if len(removed) > 0 {
		b.WriteString("## Removed resources\n\n")
		for _, id := range removed {
			rm := r.d.Resources[id].Removed
			since := ""
			if rm.Since != "" {
				since = " (since " + text(rm.Since) + ")"
			}
			fmt.Fprintf(&b, "- `%s`%s: %s\n", r.typeName(id), since, text(rm.Message))
		}
		b.WriteString("\n")
	}
	return b.Bytes()
}

func endpointHint(h string) string {
	if h != "" {
		return h
	}
	return "https://<your service>"
}

func (r renderer) header(b *bytes.Buffer, id, kind string, docs schema.Docs, dep *schema.Deprecation) {
	fmt.Fprintf(b, "# %s (%s)\n\n", r.typeName(id), kind)
	if dep != nil {
		fmt.Fprintf(b, "> [!WARNING]\n> **Deprecated.** %s\n\n", deprecationText(dep))
	}
	if docs.Summary != "" {
		fmt.Fprintf(b, "%s\n\n", text(docs.Summary))
	}
	if docs.DescriptionMD != "" {
		fmt.Fprintf(b, "%s\n\n", md(docs.DescriptionMD))
	}
	for _, n := range docs.Notes {
		kind := "NOTE"
		if n.Kind == "warning" {
			kind = "WARNING"
		}
		fmt.Fprintf(b, "> [!%s]\n%s\n\n", kind, quote(md(n.MD)))
	}
	if len(docs.Examples) > 0 {
		b.WriteString("## Example usage\n\n")
		for _, ex := range docs.Examples {
			if ex.Title != "" {
				fmt.Fprintf(b, "### %s\n\n", text(ex.Title))
			}
			fmt.Fprintf(b, "%s\n", fence("hcl", r.rewrite(ex.HCL)))
		}
	}
}

func (r renderer) resource(id string, res *schema.Resource) []byte {
	var b bytes.Buffer
	r.header(&b, id, "Resource", res.Docs, res.Deprecation)
	b.WriteString("## Schema\n\n")
	forceNew := !res.Lifecycle.Update
	extra := map[string]string{ContractAttribute: "(String) Contract digest of the Link definition this instance was last created, updated or imported with. Added and managed by TerraLink."}
	r.attributes(&b, "", res.Attributes, forceNew, extra)

	r.behaviour(&b, res)

	if res.Lifecycle.Import {
		b.WriteString("## Import\n\n")
		if res.Identity.ImportIDDescription != "" {
			fmt.Fprintf(&b, "Import ID: %s\n\n", sentence(text(res.Identity.ImportIDDescription)))
		}
		name := r.typeName(id)
		fmt.Fprintf(&b, "%s\n", fence("hcl", fmt.Sprintf("import {\n  to = %s.example\n  id = \"<import ID>\"\n}", name)))
		fmt.Fprintf(&b, "%s\n", fence("shell", fmt.Sprintf("terraform import %s.example '<import ID>'", name)))
		if identityAdvertised(res) {
			attrs := make([]string, len(res.Identity.Attributes))
			for i, a := range res.Identity.Attributes {
				attrs[i] = fmt.Sprintf("    %s = \"<%s>\"", a, a)
			}
			fmt.Fprintf(&b, "With Terraform 1.12 or later, you can also import by resource identity:\n\n%s\n",
				fence("hcl", fmt.Sprintf("import {\n  to       = %s.example\n  identity = {\n%s\n  }\n}", name, strings.Join(attrs, "\n"))))
		}
	}
	r.seeAlso(&b, res.Docs.SeeAlso)
	return b.Bytes()
}

func (r renderer) dataSource(id string, ds *schema.DataSource) []byte {
	var b bytes.Buffer
	r.header(&b, id, "Data Source", ds.Docs, ds.Deprecation)
	b.WriteString("## Schema\n\n")
	r.attributes(&b, "", ds.Attributes, false, nil)
	r.seeAlso(&b, ds.Docs.SeeAlso)
	return b.Bytes()
}

func (r renderer) seeAlso(b *bytes.Buffer, ids []string) {
	if len(ids) == 0 {
		return
	}
	b.WriteString("## See also\n\n")
	for _, s := range ids {
		fmt.Fprintf(b, "- `%s`\n", text(r.rewrite(s)))
	}
	b.WriteString("\n")
}

func (r renderer) behaviour(b *bytes.Buffer, res *schema.Resource) {
	var items []string
	lc := res.Lifecycle
	if !lc.Update {
		items = append(items, "Changing any argument replaces the object; this type does not support in-place updates.")
	}
	if lc.DetachOnDelete {
		items = append(items, "Destroying this resource only detaches it: the object remains in the service, and Terraform no longer manages it.")
	}
	if lc.Async {
		items = append(items, "Operations are asynchronous. Terraform waits for them up to the provider's `operation_timeout` (default 20m); an unfinished create is saved and resumed on the next refresh.")
	}
	if lc.IdempotentCreate {
		items = append(items, "Creates are idempotent, so the provider safely retries a create whose response was lost.")
	}
	if len(lc.NaturalKey) > 0 {
		items = append(items, fmt.Sprintf("If a create response is lost, the provider finds the object by its natural key (%s) instead of creating a duplicate.", codeList(lc.NaturalKey)))
	}
	if lc.ReadAfterWrite != "" {
		items = append(items, fmt.Sprintf("Reads are eventually consistent: for %s after a write, a missing object is retried instead of being removed from state.", text(lc.ReadAfterWrite)))
	}
	if identityAdvertised(res) {
		items = append(items, fmt.Sprintf("Exposes resource identity (%s) to Terraform 1.12 or later.", codeList(res.Identity.Attributes)))
	}
	if res.SchemaVersion > 0 {
		items = append(items, fmt.Sprintf("Schema version %d. State from earlier versions is upgraded automatically.", res.SchemaVersion))
	}
	if len(items) == 0 {
		return
	}
	b.WriteString("## Behaviour\n\n")
	for _, it := range items {
		fmt.Fprintf(b, "- %s\n", it)
	}
	b.WriteString("\n")
}

// attributes renders Required, Optional and Read-Only groups, then a
// section for each nested attribute.
func (r renderer) attributes(b *bytes.Buffer, path string, attrs map[string]*schema.Attribute, forceNew bool, extra map[string]string) {
	type group struct {
		title string
		lines []string
	}
	groups := []*group{{title: "Required"}, {title: "Optional"}, {title: "Read-Only"}}
	var nested []string
	for _, name := range sortedKeys(attrs) {
		a := attrs[name]
		g := groups[2]
		switch {
		case a.Required:
			g = groups[0]
		case a.Optional:
			g = groups[1]
		}
		anchor := ""
		if a.Type == schema.TypeNested {
			nested = append(nested, name)
			anchor = fmt.Sprintf(" (see [below for nested schema](#%s))", anchorFor(join(path, name)))
		}
		g.lines = append(g.lines, fmt.Sprintf("- `%s` (%s)%s%s", name, typeLabel(a), anchor, r.details(a, forceNew)))
	}
	for _, name := range sortedKeys(extra) {
		groups[2].lines = append(groups[2].lines, fmt.Sprintf("- `%s` %s", name, extra[name]))
	}
	for _, g := range groups {
		if len(g.lines) == 0 {
			continue
		}
		level := 3
		if path != "" {
			level = 4
		}
		fmt.Fprintf(b, "%s %s\n\n%s\n\n", strings.Repeat("#", level), g.title, strings.Join(g.lines, "\n"))
	}
	for _, name := range nested {
		p := join(path, name)
		fmt.Fprintf(b, "<a id=\"%s\"></a>\n### Nested schema for `%s`\n\n", anchorFor(p), p)
		r.attributes(b, p, attrs[name].Attributes, forceNew, nil)
	}
}

func (r renderer) details(a *schema.Attribute, forceNew bool) string {
	var parts []string
	if a.Description != "" && a.DescriptionMD == "" {
		parts = append(parts, sentence(text(a.Description)))
	}
	if a.DescriptionMD != "" {
		parts = append(parts, sentence(md(a.DescriptionMD)))
	}
	if a.Validators != nil {
		parts = append(parts, validatorText(a.Validators)...)
	}
	if a.Default != nil {
		raw, _ := json.Marshal(a.Default)
		parts = append(parts, fmt.Sprintf("Defaults to `%s`.", codeText(string(raw))))
	}
	if a.Example != "" {
		parts = append(parts, fmt.Sprintf("Example: `%s`.", codeText(a.Example)))
	}
	configurable := a.Required || a.Optional
	if configurable && (a.ReplaceOnChange || forceNew) && !a.WriteOnly {
		parts = append(parts, "Changing this forces a new object.")
	}
	if a.Sensitive && !a.WriteOnly {
		parts = append(parts, "Sensitive: hidden in plan output, but stored in state.")
	}
	if a.WriteOnly {
		parts = append(parts, "Write-only: sent to the service but never stored in plan or state (requires Terraform 1.11 or later).")
	}
	if a.Computed && configurable && a.Default == nil {
		parts = append(parts, "Computed by the service when not set.")
	}
	if a.KeepPrior != nil {
		parts = append(parts, keepPriorText(a))
	}
	if a.Deprecation != nil {
		parts = append(parts, "**Deprecated:** "+deprecationText(a.Deprecation))
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

func validatorText(v *schema.Validators) []string {
	var out []string
	switch {
	case v.MinLength != nil && v.MaxLength != nil:
		out = append(out, fmt.Sprintf("Length between %d and %d.", *v.MinLength, *v.MaxLength))
	case v.MinLength != nil:
		out = append(out, fmt.Sprintf("At least %d characters.", *v.MinLength))
	case v.MaxLength != nil:
		out = append(out, fmt.Sprintf("At most %d characters.", *v.MaxLength))
	}
	if v.Pattern != "" {
		out = append(out, fmt.Sprintf("Must match `%s`.", codeText(v.Pattern)))
	}
	if len(v.OneOf) > 0 {
		if len(v.OneOfDocs) == 0 {
			out = append(out, fmt.Sprintf("One of %s.", codeList(v.OneOf)))
		} else {
			var items []string
			for _, o := range v.OneOf {
				if d := v.OneOfDocs[o]; d != "" {
					items = append(items, fmt.Sprintf("`%s` (%s)", codeText(o), text(d)))
				} else {
					items = append(items, fmt.Sprintf("`%s`", codeText(o)))
				}
			}
			out = append(out, "One of "+strings.Join(items, ", ")+".")
		}
	}
	switch {
	case v.Min != nil && v.Max != nil:
		out = append(out, fmt.Sprintf("Between %d and %d.", *v.Min, *v.Max))
	case v.Min != nil:
		out = append(out, fmt.Sprintf("At least %d.", *v.Min))
	case v.Max != nil:
		out = append(out, fmt.Sprintf("At most %d.", *v.Max))
	}
	switch {
	case v.MinItems != nil && v.MaxItems != nil:
		out = append(out, fmt.Sprintf("Between %d and %d items.", *v.MinItems, *v.MaxItems))
	case v.MinItems != nil:
		out = append(out, fmt.Sprintf("At least %d items.", *v.MinItems))
	case v.MaxItems != nil:
		out = append(out, fmt.Sprintf("At most %d items.", *v.MaxItems))
	}
	return out
}

func deprecationText(d *schema.Deprecation) string {
	s := sentence(text(d.Message))
	if d.Replacement != "" {
		if identRE.MatchString(d.Replacement) {
			s += fmt.Sprintf(" Use `%s` instead.", d.Replacement)
		} else {
			s += " Instead: " + sentence(text(d.Replacement))
		}
	}
	if d.Since != "" {
		s += fmt.Sprintf(" Deprecated since %s.", text(d.Since))
	}
	if d.RemovalAfter != "" {
		s += fmt.Sprintf(" May be removed after %s.", text(d.RemovalAfter))
	}
	return s
}

// typeLabel names a type the way Terraform Registry docs do.
func typeLabel(a *schema.Attribute) string {
	if a.Type == schema.TypeNested {
		switch a.Nesting {
		case schema.NestingList:
			return "Attributes List"
		case schema.NestingSet:
			return "Attributes Set"
		case schema.NestingMap:
			return "Attributes Map"
		}
		return "Attributes"
	}
	return specLabel(&schema.TypeSpec{Type: a.Type, Element: a.Element, Fields: a.Fields})
}

func specLabel(t *schema.TypeSpec) string {
	switch t.Type {
	case schema.TypeString:
		return "String"
	case schema.TypeBool:
		return "Boolean"
	case schema.TypeInt64, schema.TypeNumber:
		return "Number"
	case schema.TypeList, schema.TypeSet, schema.TypeMap:
		kind := map[string]string{schema.TypeList: "List", schema.TypeSet: "Set", schema.TypeMap: "Map"}[t.Type]
		if t.Element == nil {
			return kind
		}
		return kind + " of " + specLabel(t.Element)
	case schema.TypeObject:
		return "Object"
	}
	return t.Type
}

// keepPriorText describes keep_prior for an attribute's documentation.
func keepPriorText(a *schema.Attribute) string {
	s := "Keeps its previous value when the resource changes"
	if a.Optional {
		s = "Keeps its previous value unless configured"
	}
	if deps := a.KeepPrior.UnlessChanged; len(deps) > 0 {
		names := make([]string, len(deps))
		for i, n := range deps {
			names[i] = "`" + n + "`"
		}
		s += "; it is recomputed when " + strings.Join(names, " or ") + " changes"
	}
	return s + "."
}

// identityAdvertised mirrors the provider's rule: identity is offered only
// when every identity attribute can never change for an existing object.
func identityAdvertised(res *schema.Resource) bool {
	if len(res.Identity.Attributes) == 0 {
		return false
	}
	for _, name := range res.Identity.Attributes {
		a := res.Attributes[name]
		if a == nil {
			return false
		}
		switch {
		case a.Computed && a.Stable && !a.Optional && !a.Required:
		case a.Required && (a.ReplaceOnChange || !res.Lifecycle.Update):
		default:
			return false
		}
	}
	return true
}

// rewrite replaces the default prefix in example HCL with the project's.
func (r renderer) rewrite(hcl string) string {
	if r.prefix == DefaultPrefix {
		return hcl
	}
	typeRE := regexp.MustCompile(`\b` + DefaultPrefix + `(_` + regexp.QuoteMeta(r.d.Link.ID) + `_[a-z0-9_]+)`)
	hcl = typeRE.ReplaceAllString(hcl, r.prefix+"$1")
	hcl = regexp.MustCompile(`(provider\s*=\s*)`+DefaultPrefix+`\.`).ReplaceAllString(hcl, "${1}"+r.prefix+".")
	hcl = regexp.MustCompile(`provider\s+"`+DefaultPrefix+`"`).ReplaceAllString(hcl, `provider "`+r.prefix+`"`)
	return hcl
}

// text escapes plain text for Markdown: HTML and Vue interpolation are
// neutralised, and line breaks become spaces.
func text(s string) string {
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "", "\n", " ").Replace(s)
	return noMustache(s)
}

// md passes author Markdown through, neutralising Vue interpolation.
func md(s string) string { return noMustache(strings.TrimSpace(s)) }

func noMustache(s string) string {
	return strings.NewReplacer("{{", "&#123;&#123;", "}}", "&#125;&#125;").Replace(s)
}

// urlText makes a URL safe inside an autolink.
func urlText(s string) string {
	return strings.NewReplacer("<", "%3C", ">", "%3E", " ", "%20", "\n", "").Replace(s)
}

// codeText makes s safe inside a single-backtick code span.
func codeText(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "`", "'"), "\n", " ") }

func codeList(items []string) string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = "`" + codeText(s) + "`"
	}
	return strings.Join(out, ", ")
}

// fence wraps code in a fence longer than any backtick run inside it.
func fence(lang, code string) string {
	n := 3
	for run := 0; ; {
		i := strings.Index(code[run:], "`")
		if i < 0 {
			break
		}
		j := run + i
		k := j
		for k < len(code) && code[k] == '`' {
			k++
		}
		n = max(n, k-j+1)
		run = k
	}
	f := strings.Repeat("`", n)
	return f + lang + "\n" + strings.TrimRight(code, "\n") + "\n" + f + "\n"
}

func quote(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	return strings.Join(lines, "\n")
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "`") {
		return s
	}
	return s + "."
}

func dash(summary string) string {
	if summary == "" {
		return ""
	}
	return ": " + text(summary)
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func anchorFor(path string) string { return "nested-" + strings.ReplaceAll(path, ".", "--") }

func live(m map[string]*schema.Resource) []string {
	var out []string
	for _, id := range sortedKeys(m) {
		if m[id].Removed == nil {
			out = append(out, id)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
