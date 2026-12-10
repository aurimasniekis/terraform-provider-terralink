package conformance_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/examples/platform-link/platformlink"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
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
	cfg.Endpoint = srv.URL + cfg.Endpoint // Endpoint holds the mount path, if any
	rep, err := conformance.Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rep.String())
	return rep
}

var fooFixtures = conformance.Fixtures{
	Resources: map[string]conformance.ResourceFixture{
		"widget": {
			Create: map[string]any{"name": "conformance", "region": "eu-west", "tags": map[string]any{"a": "b"}},
			Update: map[string]any{"name": "renamed", "region": "eu-west", "size": 3},
		},
	},
	DataSources: map[string]conformance.DataSourceFixture{
		"widget": {Config: map[string]any{"id": "${widget.id}"}},
	},
}

func TestFooGatewayConforms(t *testing.T) {
	frozen, err := foolink.New(foolink.NewStore())
	if err != nil {
		t.Fatal(err)
	}
	rep := run(t, gateway.MustNew([]*link.Frozen{frozen}), conformance.Config{Document: parsed(t, frozen), Fixtures: fooFixtures})
	if rep.Failed() {
		t.Fatal("Foo gateway failed conformance")
	}
	if n := count(rep, conformance.Pass); n < 15 {
		t.Fatalf("only %d checks passed; fixtures not exercised?", n)
	}
}

func TestPlatformGatewayConforms(t *testing.T) {
	frozen, err := platformlink.New(platformlink.NewStore())
	if err != nil {
		t.Fatal(err)
	}
	g := gateway.MustNew([]*link.Frozen{frozen}, gateway.WithPathPrefix("/terraform"))
	mux := http.NewServeMux()
	mux.Handle("/terraform/", g)
	rep := run(t, mux, conformance.Config{
		Endpoint: "/terraform",
		Document: parsed(t, frozen),
		Fixtures: conformance.Fixtures{
			Resources: map[string]conformance.ResourceFixture{"service": {
				Create: map[string]any{
					"name":      "conformance",
					"container": map[string]any{"image": "nginx:1", "env": map[string]any{"A": "1"}},
					"volume":    []any{map[string]any{"name": "data", "size_gb": 5, "mount_path": "/data"}},
					"route":     map[string]any{"example.com": map[string]any{"path_prefix": "/"}},
					"ports":     []any{80, 443},
				},
				Update: map[string]any{"name": "conformance", "replicas": 4, "cpu": json.Number("1.5"), "container": map[string]any{"image": "nginx:2"}},
			}},
			DataSources: map[string]conformance.DataSourceFixture{"service": {Config: map[string]any{"name": "conformance"}}},
		},
	})
	if rep.Failed() {
		t.Fatal("Platform gateway failed conformance")
	}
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
		}},
	})
	if rep.Failed() {
		t.Fatal("Ops gateway failed conformance")
	}
	for _, want := range []string{"lookup by natural key", "resource job: update returns"} {
		found := false
		for _, r := range rep.Results {
			found = found || (r.Status == conformance.Pass && strings.Contains(r.Name, want))
		}
		if !found {
			t.Errorf("no passing check %q", want)
		}
	}
}

// The suite must catch broken gateways, or passing it means nothing.
func TestBrokenGatewaysFail(t *testing.T) {
	frozen, _ := foolink.New(foolink.NewStore())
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
			fr, _ := foolink.New(foolink.NewStore())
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

func count(r *conformance.Report, s conformance.Status) int {
	n := 0
	for _, x := range r.Results {
		if x.Status == s {
			n++
		}
	}
	return n
}
