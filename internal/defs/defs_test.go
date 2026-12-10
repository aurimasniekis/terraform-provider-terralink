package defs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parse(t *testing.T, src string, env map[string]string) (*Config, error) {
	t.Helper()
	return Parse([]byte(src), "/project/terralink.hcl", func(k string) string { return env[k] })
}

func TestParseFull(t *testing.T) {
	cfg, err := parse(t, `
terralink {
  version = 1
  prefix  = "tl"
}

link "foo" {
  source  = "https://foo.example.com/terralink/v1/links/foo/schema"
  digest  = "sha256:3235198a02eee238a4af8a80afa42df1e35c4bc2407fd70a7bb59df7da095231"
  headers = { Authorization = "Bearer ${env("FOO_SCHEMA_TOKEN")}" }
  timeout = "10s"
  tls {
    ca_file = "certs/ca.pem"
  }
}

link "bar" {
  source = "./schemas/bar.json"
}
`, map[string]string{"FOO_SCHEMA_TOKEN": "s3cr3t"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Prefix != "tl" || len(cfg.Links) != 2 || cfg.Links[0].ID != "bar" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	bar, foo := cfg.Links[0], cfg.Links[1]
	if bar.Kind != SourceFile || bar.FilePath != filepath.Clean("/project/schemas/bar.json") {
		t.Fatalf("bar: %+v", bar)
	}
	if foo.Kind != SourceURL || foo.CAFile != filepath.Clean("/project/certs/ca.pem") || foo.Timeout.String() != "10s" {
		t.Fatalf("foo: %+v", foo)
	}
	h, err := foo.Headers()
	if err != nil || h["Authorization"] != "Bearer s3cr3t" {
		t.Fatalf("headers: %v %v", h, err)
	}
}

func TestHeadersAreLazy(t *testing.T) {
	cfg, err := parse(t, `link "foo" {
  source  = "https://foo.example.com/s.json"
  headers = { Authorization = env("MISSING") }
}`, nil)
	if err != nil {
		t.Fatalf("parse must not evaluate headers: %v", err)
	}
	if _, err := cfg.Links[0].Headers(); err == nil || !strings.Contains(err.Error(), "MISSING is not set") {
		t.Fatalf("expected missing env error, got %v", err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		`terralink { version = 2 }`:                                                      "Unsupported terralink.hcl version",
		"terralink {\n  version = 1\n  prefix = \"my_prefix\"\n}":                        "Invalid prefix",
		`link "Foo" { source = "./a.json" }`:                                             "Invalid link id",
		`link "foo_bar" { source = "./a.json" }`:                                         "Invalid link id",
		`link "foo" { source = "http://example.com/a.json" }`:                            "Insecure source URL",
		`link "foo" { source = "ftp://example.com/a.json" }`:                             "Unsupported source",
		`link "foo" { source = "https://u:p@example.com/a.json" }`:                       "Credentials in source URL",
		"link \"foo\" {\n  source = \"./a.json\"\n  digest = \"md5:abc\"\n}":             "Invalid digest",
		"link \"foo\" {\n  source = \"./a.json\"\n  timeout = \"1h\"\n}":                 "Invalid timeout",
		"link \"foo\" {\n  source = \"./a.json\"\n  endpoint = \"https://x\"\n}":         "runtime settings",
		"link \"foo\" { source = \"./a.json\" }\nlink \"foo\" { source = \"./b.json\" }": "Duplicate link",
		"link \"foo\" {\n  source = \"./a.json\"\n  headers = { A = \"b\" }\n}":          "Headers on a file source",
	}
	for src, want := range cases {
		_, err := parse(t, src, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", src, err, want)
		}
	}
}

func TestLoopbackHTTPAllowed(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:8080/s.json", "http://localhost/s.json", "http://[::1]:9/s.json"} {
		if _, err := parse(t, `link "foo" { source = "`+u+`" }`, nil); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	if _, found, err := Discover(func(string) string { return "" }, dir); found || err != nil {
		t.Fatalf("empty dir: found=%v err=%v", found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p, found, err := Discover(func(string) string { return "" }, dir)
	if !found || err != nil || p != filepath.Join(dir, FileName) {
		t.Fatalf("cwd file: %s %v %v", p, found, err)
	}
	other := filepath.Join(t.TempDir(), "custom.hcl")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p, _, err = Discover(func(k string) string {
		if k == EnvConfig {
			return other
		}
		return ""
	}, dir)
	if err != nil || p != other {
		t.Fatalf("env override: %s %v", p, err)
	}
	if _, _, err := Discover(func(k string) string {
		if k == EnvConfig {
			return "nope.hcl"
		}
		return ""
	}, dir); err == nil {
		t.Fatal("missing TERRALINK_CONFIG target accepted")
	}
}
