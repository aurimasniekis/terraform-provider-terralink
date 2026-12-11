package conformance_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// planStore backs a "plan" resource with a keep_prior service default.
// Deletes only detach when detach is set; they do nothing at all when
// noopDelete is set.
type planStore struct {
	mu         sync.Mutex
	n          int
	items      map[string]map[string]any
	breakTier  bool
	detach     bool
	noopDelete bool
	detached   map[string]bool
}

func (s *planStore) Create(_ context.Context, r *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := r.Planned.Map()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	m["id"] = fmt.Sprintf("p-%d", s.n)
	if m["tier"] == nil {
		m["tier"] = "standard"
	}
	s.items[m["id"].(string)] = m
	return &link.CreateResponse{State: m}, nil
}

func (s *planStore) Read(_ context.Context, r *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := r.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.items[id]; ok {
		return &link.ReadResponse{State: m}, nil
	}
	return nil, link.NotFound("plan %s", id)
}

func (s *planStore) Update(_ context.Context, r *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, _ := r.Planned.Map()
	id, _ := r.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if m["tier"] == nil {
		m["tier"] = s.items[id]["tier"]
	}
	if s.breakTier {
		m["tier"] = "premium"
	}
	m["id"] = id
	s.items[id] = m
	return &link.UpdateResponse{State: m}, nil
}

func (s *planStore) Delete(_ context.Context, r *link.DeleteRequest) error {
	id, _ := r.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.detach:
		s.detached[id] = true
	case s.noopDelete:
	default:
		delete(s.items, id)
	}
	return nil
}

func planLink(t *testing.T, s *planStore, detach bool) *link.Frozen {
	t.Helper()
	l := link.New(link.Info{ID: "plans", Name: "Plans", Version: "1.0.0"})
	err := l.Resource("plan", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, DetachOnDelete: detach},
		Attributes: map[string]*schema.Attribute{
			"id":   {Type: schema.TypeString, Computed: true, Stable: true},
			"name": {Type: schema.TypeString, Required: true},
			"tier": {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{}},
		},
	}, s)
	if err != nil {
		t.Fatal(err)
	}
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func planRun(t *testing.T, s *planStore, detach bool) *conformance.Report {
	t.Helper()
	f := planLink(t, s, detach)
	return run(t, gateway.MustNew([]*link.Frozen{f}), conformance.Config{
		Document: parsed(t, f),
		Fixtures: conformance.Fixtures{Resources: map[string]conformance.ResourceFixture{
			"plan": {Create: map[string]any{"name": "a"}, Update: map[string]any{"name": "b"}},
		}},
	})
}

func result(rep *conformance.Report, name string) (conformance.Result, bool) {
	for _, r := range rep.Results {
		if strings.Contains(r.Name, name) {
			return r, true
		}
	}
	return conformance.Result{}, false
}

func newPlanStore() *planStore {
	return &planStore{items: map[string]map[string]any{}, detached: map[string]bool{}}
}

func TestKeepPriorKeptByCorrectGateway(t *testing.T) {
	rep := planRun(t, newPlanStore(), false)
	if rep.Failed() {
		t.Fatal("a gateway that keeps the prior tier failed")
	}
	if r, ok := result(rep, "update returns a conforming state"); !ok || r.Status != conformance.Pass {
		t.Fatalf("update check: %+v", r)
	}
}

// The SDK itself refuses a handler result that changes the kept value.
func TestKeepPriorChangedBySDKHandlerFails(t *testing.T) {
	s := newPlanStore()
	s.breakTier = true
	rep := planRun(t, s, false)
	r, ok := result(rep, "resource plan: update")
	if !ok || r.Status != conformance.Fail || !strings.Contains(r.Detail, "tier") {
		t.Fatalf("a gateway that changes an unconfigured keep_prior value passed: %+v", r)
	}
}

// A gateway in another language that changes the kept value fails the
// suite's own planned-values check on update.
func TestKeepPriorChangedByRawGatewayFails(t *testing.T) {
	f := planLink(t, newPlanStore(), false)
	g := gateway.MustNew([]*link.Frozen{f})
	rewrite := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/resources/plan/update") {
			g.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, r)
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		body := strings.Replace(rec.Body.String(), `"tier":"standard"`, `"tier":"premium"`, 1)
		w.Header().Del("Content-Length")
		w.WriteHeader(rec.Code)
		_, _ = w.Write([]byte(body))
	})
	rep := run(t, rewrite, conformance.Config{
		Document: parsed(t, f),
		Fixtures: conformance.Fixtures{Resources: map[string]conformance.ResourceFixture{
			"plan": {Create: map[string]any{"name": "a"}, Update: map[string]any{"name": "b"}},
		}},
	})
	r, ok := result(rep, "update returns a conforming state that keeps planned values")
	if !ok || r.Status != conformance.Fail || !strings.Contains(r.Detail, "tier") {
		t.Fatalf("update check: %+v", r)
	}
}

func TestDetachOnDeleteSkipsReadAfterDelete(t *testing.T) {
	s := newPlanStore()
	s.detach = true
	rep := planRun(t, s, true)
	if rep.Failed() {
		t.Fatal("a detaching Link failed conformance")
	}
	r, ok := result(rep, "read after delete is 404 not_found")
	if !ok || r.Status != conformance.Skip || !strings.Contains(r.Detail, "left in place by design") {
		t.Fatalf("read after delete: %+v", r)
	}
	for _, name := range []string{"delete succeeds", "deleting a deleted instance succeeds or is not_found"} {
		if r, ok := result(rep, name); !ok || r.Status != conformance.Pass {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if !strings.Contains(rep.String(), "left in place by design") {
		t.Error("report does not list the instance left in place")
	}
}

// Without the flag, a delete that leaves the object readable still fails.
func TestNoopDeleteWithoutFlagFails(t *testing.T) {
	s := newPlanStore()
	s.noopDelete = true
	rep := planRun(t, s, false)
	if r, ok := result(rep, "read after delete is 404 not_found"); !ok || r.Status != conformance.Fail {
		t.Fatalf("read after delete: %+v", r)
	}
}
