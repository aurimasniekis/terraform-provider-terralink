package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func TestValidate(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"validate", "../../examples/foo-link/schemas/foo.schema.json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "ok: foo") || !strings.Contains(out.String(), "sha256:") {
		t.Fatalf("unexpected output %q", out.String())
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte(`{"format":"terralink.schema/v1","link":{"id":"Bad"}}`), 0o600)
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"validate", bad}, &out, &errOut); code != 1 || errOut.Len() == 0 {
		t.Fatalf("invalid definition: exit %d, stderr %q", code, errOut.String())
	}
}

func TestVersionCommand(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v0.1.0"
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"version"}, &out, &errOut); code != 0 || out.String() != "terralink v0.1.0\n" {
		t.Fatalf("exit %d, output %q", code, out.String())
	}
}

func TestConformanceCommand(t *testing.T) {
	frozen, _ := foolink.New(foolink.NewStore())
	g := gateway.MustNew([]*link.Frozen{frozen})
	srv := httptest.NewServer(g)
	defer srv.Close()
	fx := filepath.Join(t.TempDir(), "fixtures.json")
	_ = os.WriteFile(fx, []byte(`{"resources":{"widget":{"create":{"name":"a","region":"eu-west"}}},"data_sources":{"widget":{"config":{"id":"${widget.id}"}}}}`), 0o600)
	t.Setenv("CONFORMANCE_TOKEN", "secret")
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"conformance", "--endpoint", srv.URL, "--link", "foo", "--fixtures", fx, "-H", "Authorization: Bearer ${CONFORMANCE_TOKEN}"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if strings.Contains(out.String(), "secret") {
		t.Fatal("output leaks a header value")
	}
	if !strings.Contains(out.String(), "0 failed") {
		t.Fatalf("unexpected report:\n%s", out.String())
	}
}

func TestDiffCommand(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.ReadFile("../../examples/foo-link/schemas/foo.schema.json")
	newDoc := strings.Replace(string(old), `"version": "1.0.0"`, `"version": "1.1.0"`, 1)
	newDoc = strings.Replace(newDoc, `"replace_on_change": true`, `"replace_on_change": false`, 1)
	breaking := strings.Replace(string(old), `"import": true`, `"import": false`, 1)
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		_ = os.WriteFile(p, []byte(s), 0o600)
		return p
	}
	o, n, b := write("old.json", string(old)), write("new.json", newDoc), write("breaking.json", breaking)
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"diff", o, n}, &out, &errOut); code != 0 {
		t.Fatalf("compatible change: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "1.0.0") || !strings.Contains(out.String(), "INFO") {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
	out.Reset()
	if code := run(context.Background(), []string{"diff", o, b}, &out, &errOut); code != 1 || !strings.Contains(out.String(), "BREAKING") {
		t.Fatalf("breaking change: exit %d\n%s", code, out.String())
	}
	out.Reset()
	if code := run(context.Background(), []string{"diff", "--fail-on", "never", "--json", o, b}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"level": "breaking"`) {
		t.Fatalf("--fail-on never --json: exit %d\n%s", code, out.String())
	}
}

func TestDocsCommand(t *testing.T) {
	dir := t.TempDir()
	src := "../../examples/foo-link/schemas/foo.schema.json"
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"docs", "--out", dir, "--check", src}, &out, &errOut); code != 1 {
		t.Fatalf("--check on an empty directory: exit %d", code)
	}
	if code := run(context.Background(), []string{"docs", "--out", dir, "--prefix", "acme", src}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	page, err := os.ReadFile(filepath.Join(dir, "resources", "widget.md"))
	if err != nil || !strings.Contains(string(page), "# acme_foo_widget (Resource)") || !strings.Contains(string(page), `resource "acme_foo_widget"`) {
		t.Fatalf("page not rendered with the prefix: %v\n%s", err, page)
	}
	errOut.Reset()
	if code := run(context.Background(), []string{"docs", "--out", dir, "--prefix", "acme", "--check", src}, &out, &errOut); code != 0 {
		t.Fatalf("--check after writing: exit %d: %s", code, errOut.String())
	}
	if code := run(context.Background(), []string{"docs", "--out", dir, "--check", src}, &out, &errOut); code != 1 {
		t.Fatal("--check with another prefix should report stale pages")
	}
}

func TestValidateChecksExamples(t *testing.T) {
	raw, err := os.ReadFile("../../examples/foo-link/schemas/foo.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := schema.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	d := p.Document
	d.Resources["widget"].Docs.Examples = []schema.Example{
		{HCL: "resource \"tl_foo_widget\" \"a\" {\n  name = \"a\"\n  colour = \"red\"\n  id = \"x\"\n  count = 2\n}\nresource \"tl_foo_gadget\" \"b\" {}\nresource \"aws_s3_bucket\" \"ignored\" { anything = 1 }"},
		{HCL: "resource \"tl_foo_widget\" {"},
	}
	problems := strings.Join(checkExamples(d), "\n")
	for _, want := range []string{`unknown argument "colour"`, `"id" is read-only`, `missing required argument "region"`, `"tl_foo_gadget": the Link defines no such type`, "examples[1]: invalid HCL"} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing problem %q in:\n%s", want, problems)
		}
	}
	for _, bad := range []string{"count", "aws_s3_bucket"} {
		if strings.Contains(problems, bad) {
			t.Errorf("unexpected problem about %s:\n%s", bad, problems)
		}
	}
}
