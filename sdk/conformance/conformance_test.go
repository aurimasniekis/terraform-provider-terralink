package conformance_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/internal/testlink"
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

func freeze(t *testing.T) *link.Frozen {
	t.Helper()
	f, err := testlink.New("1.0.0", testlink.NewStore()).Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

var fooFixtures = conformance.Fixtures{
	Resources: map[string]conformance.ResourceFixture{
		"widget": {
			Create: map[string]any{"name": "conformance", "region": "eu-west"},
			Update: map[string]any{"name": "renamed", "region": "eu-west", "size": 3},
		},
	},
	DataSources: map[string]conformance.DataSourceFixture{
		"widget": {Config: map[string]any{"id": "${widget.id}"}},
	},
}

func TestReferenceGatewayConforms(t *testing.T) {
	f := freeze(t)
	rep := run(t, gateway.MustNew([]*link.Frozen{f}), conformance.Config{Document: parsed(t, f), Fixtures: fooFixtures})
	if rep.Failed() {
		t.Fatal("SDK gateway failed conformance")
	}
}

// The suite must catch broken gateways, or passing it means nothing.
func TestBrokenGatewaysFail(t *testing.T) {
	frozen := freeze(t)
	doc := parsed(t, frozen)
	good := gateway.MustNew([]*link.Frozen{frozen})
	cases := map[string]struct {
		h    http.Handler
		want string
	}{
		"accepts any contract": {
			h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/handshake") {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"protocol":"v1","contract":{"link":"foo","version":"x","digest":"` + doc.Digest + `"}}`))
					return
				}
				good.ServeHTTP(w, r)
			}),
			want: "rejects an unknown contract",
		},
		"rewrites a configured value": {
			h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec := httptest.NewRecorder()
				good.ServeHTTP(rec, r)
				body := rec.Body.String()
				if strings.HasSuffix(r.URL.Path, "/create") {
					body = strings.Replace(body, `"name":"conformance"`, `"name":"CONFORMANCE"`, 1)
				}
				for k, v := range rec.Header() {
					w.Header()[k] = v
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write([]byte(body))
			}),
			want: "create returns a conforming state",
		},
		"never deletes": {
			h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/delete") {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{}`))
					return
				}
				good.ServeHTTP(w, r)
			}),
			want: "read after delete",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Fresh store per case.
			fr := freeze(t)
			good = gateway.MustNew([]*link.Frozen{fr})
			rep := run(t, tc.h, conformance.Config{Document: doc, Fixtures: fooFixtures})
			for _, r := range rep.Results {
				if r.Status == conformance.Fail && strings.Contains(r.Name, tc.want) {
					return
				}
			}
			t.Fatalf("expected a failure in %q", tc.want)
		})
	}
}
