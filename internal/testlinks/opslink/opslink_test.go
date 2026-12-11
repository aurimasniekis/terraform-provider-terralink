package opslink_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func parsed(t *testing.T, f *link.Frozen) *schema.Parsed {
	t.Helper()
	p, err := schema.Parse(f.Pretty())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func run(t *testing.T, h http.Handler, cfg conformance.Config) *conformance.Report {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	cfg.Endpoint = srv.URL + cfg.Endpoint
	rep, err := conformance.Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rep.String())
	return rep
}

func TestOpsGatewayConforms(t *testing.T) {
	frozen, err := opslink.New(opslink.NewStore())
	if err != nil {
		t.Fatal(err)
	}
	rep := run(t, gateway.MustNew([]*link.Frozen{frozen}), conformance.Config{
		Document: parsed(t, frozen),
		Fixtures: conformance.Fixtures{Resources: map[string]conformance.ResourceFixture{
			"job":    {Create: map[string]any{"name": "a"}, Update: map[string]any{"name": "b"}},
			"bucket": {Create: map[string]any{"name": "logs"}},
			"record": {Create: map[string]any{"value": "v"}},
			// keep_prior: the update keeps tier (unconfigured) and slug (name unchanged).
			"profile": {Create: map[string]any{"name": "web"}, Update: map[string]any{"name": "web", "description": "d"}},
			// detach_on_delete: read after delete is skipped by design.
			"attachment": {Create: map[string]any{"target": "shared"}},
			"mount":      {Create: map[string]any{"name": "m"}, Update: map[string]any{"name": "m2"}},
			// A secret returned once: kept on an update that does not rotate.
			"hook": {Create: map[string]any{"url": "https://example.com/a", "secret_version": 1}, Update: map[string]any{"url": "https://example.com/b", "secret_version": 1}},
		}},
	})
	if rep.Failed() {
		t.Fatal("Ops gateway failed conformance")
	}
	if !strings.Contains(rep.String(), "SKIP resource attachment: read after delete is 404 not_found: lifecycle.detach_on_delete") {
		t.Error("attachment's read after delete not skipped by design")
	}
	for _, want := range []string{"lookup by natural key", "resource job: update returns", "resource profile: update returns"} {
		found := false
		for _, r := range rep.Results {
			found = found || (r.Status == conformance.Pass && strings.Contains(r.Name, want))
		}
		if !found {
			t.Errorf("no passing check %q", want)
		}
	}
}
