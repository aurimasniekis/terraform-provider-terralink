package e2e

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

func secret(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// Credentials never appear in provider logs (at TRACE), command output,
// state, or the cache, including when authentication fails.
func TestCredentialsAreNeverLoggedOrStored(t *testing.T) {
	runtimeToken, schemaToken, wrongToken := secret("rt-"), secret("st-"), secret("wrong-")
	frozen, _ := foolink.New(foolink.NewStore())
	g := gateway.MustNew([]*link.Frozen{frozen})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+runtimeToken {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"unauthenticated","summary":"Invalid token"}]}`))
			return
		}
		g.ServeHTTP(w, r)
	}))
	t.Cleanup(api.Close)
	schemaHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Schema-Token") != schemaToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(frozen.Pretty())
	}))
	t.Cleanup(schemaHost.Close)

	w := newWorkspace(t, map[string]string{
		"terralink.hcl": fmt.Sprintf(`link "foo" {
  source  = %q
  headers = { X-Schema-Token = env("SCHEMA_TOKEN") }
}
`, schemaHost.URL+"/foo.schema.json"),
		"main.tf": `
terraform {
  required_providers {
    terralink = { source = "aurimasniekis/terralink" }
  }
}
variable "token" {
  type      = string
  sensitive = true
}
provider "terralink" {
  endpoint = "` + api.URL + `"
  headers  = { Authorization = "Bearer ${var.token}" }
}
resource "terralink_foo_widget" "a" {
  name   = "redaction"
  region = "eu-west"
}
`,
	})
	logPath := filepath.Join(t.TempDir(), "terraform.log")
	env := func(token string) []string {
		return []string{"TF_VAR_token=" + token, "SCHEMA_TOKEN=" + schemaToken, "TF_LOG=TRACE", "TF_LOG_PATH=" + logPath}
	}
	var outputs []string
	outputs = append(outputs, w.mustRun(env(runtimeToken), "apply", "-auto-approve", "-input=false"))
	bad, err := w.run(env(wrongToken), "apply", "-auto-approve", "-input=false", "-refresh=true")
	if err == nil || !strings.Contains(bad, "Invalid token") {
		t.Fatalf("wrong token should fail with the gateway's message:\n%s", bad)
	}
	outputs = append(outputs, bad)
	outputs = append(outputs, w.mustRun(env(runtimeToken), "destroy", "-auto-approve", "-input=false"))

	logs, err := os.ReadFile(logPath)
	if err != nil || len(logs) == 0 {
		t.Fatalf("no TRACE log captured: %v", err)
	}
	var providerLines []string
	for _, line := range strings.Split(string(logs), "\n") {
		if strings.Contains(line, "terraform-provider-terralink") || strings.Contains(line, "@module=terralink") {
			providerLines = append(providerLines, line)
		}
	}
	if len(providerLines) < 10 || !strings.Contains(strings.Join(providerLines, "\n"), "terralink_contract") {
		t.Fatalf("Terralink's own log lines were not captured (%d provider lines)", len(providerLines))
	}
	state, _ := os.ReadFile(filepath.Join(w.dir, "terraform.tfstate"))
	cacheFile, _ := os.ReadFile(filepath.Join(w.dir, ".terralink.cache"))
	places := map[string]string{
		"provider logs": strings.Join(providerLines, "\n"),
		"output":        strings.Join(outputs, "\n"),
		"state":         string(state),
		"cache":         string(cacheFile),
	}
	for where, text := range places {
		for name, s := range map[string]string{"runtime token": runtimeToken, "schema token": schemaToken, "wrong token": wrongToken} {
			if strings.Contains(text, s) {
				t.Errorf("%s leaked into %s", name, where)
			}
		}
	}
	// Terraform core's own TRACE log is outside Terralink's control; report
	// (not fail) if it records a value, so the docs stay accurate.
	for name, s := range map[string]string{"runtime token": runtimeToken, "schema token": schemaToken} {
		if strings.Contains(string(logs), s) {
			t.Logf("note: Terraform core's TRACE log contains the %s", name)
		}
	}
}
