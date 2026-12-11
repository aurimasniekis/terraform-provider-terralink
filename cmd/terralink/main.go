// Command terralink is tooling for Link authors and CI: it validates Link
// definitions and runs the protocol conformance suite against a gateway.
// Terraform users never need it; the provider does everything itself.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/buildinfo"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

var version = "dev"

const usage = `terralink: tooling for TerraLink Link authors

Usage:
  terralink validate <definition.json>...
  terralink diff [--fail-on breaking|warning|never] [--json] <old.json> <new.json>
  terralink conformance --endpoint URL (--schema FILE | --link ID) [flags]
  terralink docs --out DIR [--prefix P] [--check] <definition.json>
  terralink version

Run "terralink <command> -h" for the flags of a command.
`

func main() {
	version = buildinfo.Current(version)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// After the first Ctrl-C, stop catching signals so a second one kills
	// the process instead of waiting for cleanup.
	go func() {
		<-ctx.Done()
		stop()
	}()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "validate":
		return validate(args[1:], stdout, stderr)
	case "diff":
		return diff(args[1:], stdout, stderr)
	case "docs":
		return docs(args[1:], stdout, stderr)
	case "conformance":
		return runConformance(ctx, args[1:], stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, "terralink", version)
		return 0
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "terralink: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func validate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: terralink validate <definition.json>...\n\nParses and validates Link definitions exactly as the provider does, checks their example HCL against the schema, and prints their contract digests.")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	code := 0
	for _, path := range fs.Args() {
		data, err := os.ReadFile(path)
		if err == nil {
			var p *schema.Parsed
			if p, err = schema.Parse(data); err == nil {
				d := p.Document
				if problems := checkExamples(d); len(problems) > 0 {
					for _, pr := range problems {
						fmt.Fprintf(stderr, "%s: %s\n", path, pr)
					}
					code = 1
					continue
				}
				fmt.Fprintf(stdout, "%s: ok: %s %s (%d resources, %d data sources) %s\n", path, d.Link.ID, d.Link.Version, len(d.Resources), len(d.DataSources), p.Digest)
				continue
			}
		}
		fmt.Fprintf(stderr, "%s: %v\n", path, err)
		code = 1
	}
	return code
}

func diff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	failOn := fs.String("fail-on", "breaking", "exit with status 1 on changes of this level or worse: breaking, warning or never")
	asJSON := fs.Bool("json", false, "print changes as JSON")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: terralink diff [flags] <old.json> <new.json>\n\nReports what changes for users moving from the old Link definition to the new one.\n\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 || (*failOn != "breaking" && *failOn != "warning" && *failOn != "never") {
		fs.Usage()
		return 2
	}
	var docs [2]*schema.Parsed
	for i, path := range fs.Args() {
		data, err := os.ReadFile(path)
		if err == nil {
			docs[i], err = schema.Parse(data)
		}
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", path, err)
			return 1
		}
	}
	changes := schema.Diff(docs[0].Document, docs[1].Document)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if changes == nil {
			changes = []schema.Change{}
		}
		_ = enc.Encode(changes)
	} else {
		fmt.Fprintf(stdout, "%s %s (%s) → %s (%s)\n\n", docs[1].Document.Link.ID, docs[0].Document.Link.Version, short(docs[0].Digest), docs[1].Document.Link.Version, short(docs[1].Digest))
		if len(changes) == 0 {
			fmt.Fprintln(stdout, "No changes.")
		}
		for _, c := range changes {
			fmt.Fprintln(stdout, c.String())
		}
	}
	for _, c := range changes {
		if c.Level == schema.Breaking && *failOn != "never" || c.Level == schema.Warning && *failOn == "warning" {
			return 1
		}
	}
	return 0
}

func short(digest string) string {
	if len(digest) > 19 {
		return digest[:19] + "…"
	}
	return digest
}

type headerFlags map[string]string

func (h headerFlags) String() string { return "" }
func (h headerFlags) Set(s string) error {
	name, val, ok := strings.Cut(s, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return fmt.Errorf("header %q must look like 'Name: value'", s)
	}
	// Expanding ${VAR} keeps credentials out of shell history and process
	// listings: -H 'Authorization: Bearer ${FOO_API_TOKEN}'.
	h[strings.TrimSpace(name)] = os.ExpandEnv(strings.TrimSpace(val))
	return nil
}

func runConformance(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("conformance", flag.ContinueOnError)
	fs.SetOutput(stderr)
	endpoint := fs.String("endpoint", "", "gateway base URL, as in the provider block (required)")
	schemaFile := fs.String("schema", "", "Link definition file the gateway must serve")
	linkID := fs.String("link", "", "fetch the Link definition from the gateway's schema endpoint instead of --schema")
	fixtures := fs.String("fixtures", "", `JSON file with lifecycle fixtures: {"resources":{"<type>":{"create":{...},"update":{...}}},"data_sources":{"<type>":{"config":{...}}}}`)
	asyncTimeout := fs.Duration("async-timeout", 2*time.Minute, "how long to poll asynchronous operations")
	headers := headerFlags{}
	fs.Var(headers, "H", "request header 'Name: value' (repeatable); ${VAR} in the value is expanded from the environment")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: terralink conformance --endpoint URL (--schema FILE | --link ID) [flags]\n\nRuns the TerraLink protocol v1 conformance suite against a running gateway.\nLifecycle checks create, update, import and delete real objects: point it at a test environment.\n\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *endpoint == "" || (*schemaFile == "") == (*linkID == "") {
		fs.Usage()
		return 2
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var data []byte
	var err error
	if *schemaFile != "" {
		data, err = os.ReadFile(*schemaFile)
	} else {
		data, err = fetchSchema(ctx, client, *endpoint, *linkID, headers)
	}
	if err != nil {
		fmt.Fprintln(stderr, "terralink:", err)
		return 1
	}
	doc, err := schema.Parse(data)
	if err != nil {
		fmt.Fprintln(stderr, "terralink: invalid Link definition:", err)
		return 1
	}
	var fx conformance.Fixtures
	if *fixtures != "" {
		b, err := os.ReadFile(*fixtures)
		if err == nil {
			dec := json.NewDecoder(strings.NewReader(string(b)))
			dec.UseNumber()
			dec.DisallowUnknownFields()
			err = dec.Decode(&fx)
		}
		if err != nil {
			fmt.Fprintln(stderr, "terralink: fixtures:", err)
			return 1
		}
	}
	// Tell the user that cleanup is running after an interrupt.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			fmt.Fprintln(stderr, "terralink: interrupted, cleaning up… (press Ctrl-C again to exit now)")
		case <-done:
		}
	}()
	rep, err := conformance.Run(ctx, conformance.Config{
		Endpoint: *endpoint, Headers: headers, Document: doc, Fixtures: fx, HTTPClient: client, AsyncTimeout: *asyncTimeout,
	})
	if err != nil {
		fmt.Fprintln(stderr, "terralink:", err)
		return 1
	}
	fmt.Fprintf(stdout, "TerraLink conformance: %s %s (%s) at %s\n\n", doc.Document.Link.ID, doc.Document.Link.Version, doc.Digest, *endpoint)
	fmt.Fprint(stdout, rep.String())
	if rep.Failed() {
		return 1
	}
	return 0
}

func fetchSchema(ctx context.Context, c *http.Client, endpoint, linkID string, headers map[string]string) ([]byte, error) {
	u := strings.TrimRight(endpoint, "/") + protocol.BasePath + "/links/" + linkID + "/schema"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: status %d", u, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, schema.MaxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > schema.MaxDocumentBytes {
		return nil, errors.New("schema document exceeds the size limit")
	}
	return b, nil
}
