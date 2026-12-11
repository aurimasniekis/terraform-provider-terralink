package conformance_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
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

func storeLink(t *testing.T, s *testlink.Store) *link.Frozen {
	t.Helper()
	f, err := testlink.New("1.0.0", s).Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// A create whose response fails the contract check must still be deleted.
func TestFailedCreateCheckStillDeletes(t *testing.T) {
	store := testlink.NewStore()
	f := storeLink(t, store)
	good := gateway.MustNew([]*link.Frozen{f})
	// The object is created, but the response rewrites a planned value.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	})
	rep := run(t, h, conformance.Config{Document: parsed(t, f), Fixtures: fooFixtures})
	failed := false
	for _, r := range rep.Results {
		if r.Status == conformance.Fail && strings.Contains(r.Name, "create returns a conforming state") {
			failed = true
		}
	}
	if !failed {
		t.Fatal("expected the create contract check to fail")
	}
	if n := store.Len(); n != 0 {
		t.Fatalf("%d objects left behind", n)
	}
	if len(rep.CleanupFailures()) != 0 {
		t.Fatalf("unexpected cleanup failures: %v", rep.CleanupFailures())
	}
}

// A cancelled run still deletes what it created.
func TestCancelledRunStillDeletes(t *testing.T) {
	store := testlink.NewStore()
	f := storeLink(t, store)
	good := gateway.MustNew([]*link.Frozen{f})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		good.ServeHTTP(w, r)
		if strings.HasSuffix(r.URL.Path, "/update") {
			cancel()
		}
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	if _, err := conformance.Run(ctx, conformance.Config{Endpoint: srv.URL, Document: parsed(t, f), Fixtures: fooFixtures}); err != nil {
		t.Fatal(err)
	}
	if n := store.Len(); n != 0 {
		t.Fatalf("%d objects left behind after cancellation", n)
	}
}

// A delete that fails is reported separately, and fails the run.
func TestCleanupFailureIsReportedSeparately(t *testing.T) {
	store := testlink.NewStore()
	f := storeLink(t, store)
	good := gateway.MustNew([]*link.Frozen{f})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/delete") {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		good.ServeHTTP(w, r)
	})
	rep := run(t, h, conformance.Config{Document: parsed(t, f), Fixtures: fooFixtures})
	cf := rep.CleanupFailures()
	if len(cf) != 1 || !strings.HasPrefix(cf[0].Name, "cleanup: could not delete widget ") {
		t.Fatalf("cleanup failures = %v", cf)
	}
	if !rep.Failed() {
		t.Fatal("a cleanup failure must fail the run")
	}
	if !strings.Contains(rep.String(), "Cleanup failures") {
		t.Fatal("report has no cleanup section")
	}
}

// A failed idempotent retry creates a duplicate; cleanup must delete it.
func TestIdempotentRetryDuplicateIsDeleted(t *testing.T) {
	store := testlink.NewStore()
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})
	res := testlink.WidgetSchema()
	res.Lifecycle.IdempotentCreate = true
	if err := l.Resource("widget", res, store); err != nil {
		t.Fatal(err)
	}
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	// The store ignores the Idempotency-Key, so the retry makes a new id.
	h := gateway.MustNew([]*link.Frozen{f})
	fx := conformance.Fixtures{Resources: fooFixtures.Resources}
	rep := run(t, h, conformance.Config{Document: parsed(t, f), Fixtures: fx})
	failed := false
	for _, r := range rep.Results {
		if r.Status == conformance.Fail && strings.Contains(r.Name, "same Idempotency-Key") {
			failed = true
		}
	}
	if !failed {
		t.Fatal("expected the idempotent retry check to fail")
	}
	if n := store.Len(); n != 0 {
		t.Fatalf("%d objects left behind", n)
	}
	if len(rep.CleanupFailures()) != 0 {
		t.Fatalf("unexpected cleanup failures: %v", rep.CleanupFailures())
	}
}

// A create response without an identity cannot be cleaned up; that is
// reported as a cleanup failure.
func TestNoIdentityCreateIsCleanupFailure(t *testing.T) {
	store := testlink.NewStore()
	f := storeLink(t, store)
	good := gateway.MustNew([]*link.Frozen{f})
	idField := regexp.MustCompile(`"id":"[^"]*",?`)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		good.ServeHTTP(rec, r)
		body := rec.Body.String()
		if strings.HasSuffix(r.URL.Path, "/create") {
			body = idField.ReplaceAllString(body, "")
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(rec.Code)
		_, _ = w.Write([]byte(body))
	})
	rep := run(t, h, conformance.Config{Document: parsed(t, f), Fixtures: fooFixtures})
	cf := rep.CleanupFailures()
	if len(cf) != 1 || !strings.Contains(cf[0].Detail, "cannot clean up") {
		t.Fatalf("cleanup failures = %v", cf)
	}
	if !strings.Contains(rep.String(), "Cleanup failures") {
		t.Fatal("report has no cleanup section")
	}
}
