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

const secretValue = "hunter2-do-not-print"

// keyStore is a resource with a write-only attribute.
type keyStore struct {
	mu       sync.Mutex
	n        int
	keys     map[string]string // id -> name
	sawToken int               // creates and updates that received the token in config
}

func (s *keyStore) Create(_ context.Context, r *link.CreateRequest) (*link.CreateResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tok, _ := r.Config.String("token"); tok == secretValue {
		s.sawToken++
	}
	if tok, ok := r.Planned.String("token"); ok && tok != "" {
		return nil, fmt.Errorf("planned token must be null")
	}
	s.n++
	id := fmt.Sprintf("k-%d", s.n)
	name, _ := r.Planned.String("name")
	s.keys[id] = name
	return &link.CreateResponse{State: map[string]any{"id": id, "name": name, "token": nil}}, nil
}

func (s *keyStore) Read(_ context.Context, r *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := r.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok := s.keys[id]
	if !ok {
		return nil, link.NotFound("key %s not found", id)
	}
	return &link.ReadResponse{State: map[string]any{"id": id, "name": name}}, nil
}

func (s *keyStore) Update(_ context.Context, r *link.UpdateRequest) (*link.UpdateResponse, error) {
	id, _ := r.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if tok, _ := r.Config.String("token"); tok == secretValue {
		s.sawToken++
	}
	name, _ := r.Planned.String("name")
	s.keys[id] = name
	return &link.UpdateResponse{State: map[string]any{"id": id, "name": name}}, nil
}

func (s *keyStore) Delete(_ context.Context, r *link.DeleteRequest) error {
	id, _ := r.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, id)
	return nil
}

func keyLink(t *testing.T) (*link.Frozen, *keyStore) {
	t.Helper()
	store := &keyStore{keys: map[string]string{}}
	l := link.New(link.Info{ID: "keys", Name: "Keys", Version: "1.0.0"})
	err := l.Resource("key", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true},
		Attributes: map[string]*schema.Attribute{
			"id":    {Type: schema.TypeString, Computed: true, Stable: true},
			"name":  {Type: schema.TypeString, Required: true},
			"token": {Type: schema.TypeString, Optional: true, Sensitive: true, WriteOnly: true},
		},
	}, store)
	if err != nil {
		t.Fatal(err)
	}
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f, store
}

var keyFixtures = conformance.Fixtures{Resources: map[string]conformance.ResourceFixture{
	"key": {
		Create: map[string]any{"name": "one", "token": secretValue},
		Update: map[string]any{"name": "two", "token": secretValue},
	},
}}

func TestWriteOnlyAttributePassesAgainstSDKGateway(t *testing.T) {
	f, store := keyLink(t)
	rep := run(t, gateway.MustNew([]*link.Frozen{f}), conformance.Config{Document: parsed(t, f), Fixtures: keyFixtures})
	if rep.Failed() {
		t.Fatal("SDK gateway failed conformance with a write-only attribute")
	}
	if store.sawToken != 2 {
		t.Fatalf("the write-only value reached the handler's config %d times, want 2 (create and update)", store.sawToken)
	}
	if len(store.keys) != 0 {
		t.Fatalf("%d keys left behind", len(store.keys))
	}
}

// A gateway that is not built on the SDK and echoes the write-only value
// must fail, naming the attribute but not printing the value.
func TestWriteOnlyEchoFails(t *testing.T) {
	for _, op := range []string{"/create", "/read"} {
		t.Run(op, func(t *testing.T) {
			f, _ := keyLink(t)
			good := gateway.MustNew([]*link.Frozen{f})
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec := httptest.NewRecorder()
				good.ServeHTTP(rec, r)
				body := rec.Body.String()
				if strings.HasSuffix(r.URL.Path, op) {
					body = strings.Replace(body, `"token":null`, `"token":"`+secretValue+`"`, 1)
				}
				for k, v := range rec.Header() {
					w.Header()[k] = v
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write([]byte(body))
			})
			rep := run(t, h, conformance.Config{Document: parsed(t, f), Fixtures: keyFixtures})
			found := false
			for _, r := range rep.Results {
				if r.Status != conformance.Fail {
					continue
				}
				if strings.Contains(r.Detail, secretValue) {
					t.Fatalf("report prints the write-only value: %s", r.Detail)
				}
				if strings.Contains(r.Detail, `"token"`) && strings.Contains(r.Detail, "write-only") {
					found = true
				}
			}
			if !found {
				t.Fatal("expected a failure naming the write-only attribute")
			}
			if strings.Contains(rep.String(), secretValue) {
				t.Fatal("the report prints the write-only value")
			}
		})
	}
}
