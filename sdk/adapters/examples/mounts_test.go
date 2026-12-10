package examples_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/adapters/examples"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
)

const key = "test-key"

var fixtures = conformance.Fixtures{Resources: map[string]conformance.ResourceFixture{
	"note": {Create: map[string]any{"name": "a", "body": "x"}, Update: map[string]any{"name": "a", "body": "y"}},
}}

func TestFrameworkMounts(t *testing.T) {
	for name, mount := range map[string]func(*gateway.Gateway, string) http.Handler{
		"net/http": examples.NetHTTP, "chi": examples.Chi, "gin": examples.Gin, "echo": examples.Echo, "gorilla/mux": examples.Gorilla,
	} {
		t.Run(name, func(t *testing.T) {
			frozen, err := examples.NewNotesLink()
			if err != nil {
				t.Fatal(err)
			}
			h := mount(gateway.MustNew([]*link.Frozen{frozen}), key)
			rep := linktest.Conformance(t, h, examples.Mount, frozen, fixtures, map[string]string{"X-Api-Key": key})
			passed := 0
			for _, r := range rep.Results {
				if r.Status == conformance.Pass {
					passed++
				}
			}
			if passed < 15 {
				t.Errorf("only %d checks passed", passed)
			}

			// The service's middleware guards every route, including discovery.
			srv := httptest.NewServer(h)
			defer srv.Close()
			for _, p := range []string{"/.well-known/terralink", "/terralink/v1/links/notes/schema"} {
				res, err := http.Get(srv.URL + examples.Mount + p)
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				if res.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
					t.Errorf("%s without a key: status %d", p, res.StatusCode)
				}
			}
		})
	}
}
