package conformance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	byKey    map[string]string // idempotency key -> id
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
	if id, ok := s.byKey[r.IdempotencyKey]; ok && r.IdempotencyKey != "" {
		return &link.CreateResponse{State: map[string]any{"id": id, "name": s.keys[id], "token": nil}}, nil
	}
	s.n++
	id := fmt.Sprintf("k-%d", s.n)
	name, _ := r.Planned.String("name")
	s.keys[id] = name
	if r.IdempotencyKey != "" {
		s.byKey[r.IdempotencyKey] = id
	}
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

func (s *keyStore) Import(_ context.Context, r *link.ImportRequest) (*link.ImportResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok := s.keys[r.ID]
	if !ok {
		return nil, link.NotFound("key %s not found", r.ID)
	}
	return &link.ImportResponse{State: map[string]any{"id": r.ID, "name": name}}, nil
}

func (s *keyStore) Find(_ context.Context, r *link.FindRequest) (*link.FindResponse, error) {
	name, _ := r.Planned.String("name")
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, n := range s.keys {
		if n == name {
			return &link.FindResponse{State: map[string]any{"id": id, "name": n}}, nil
		}
	}
	return nil, link.NotFound("no key named %s", name)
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
	store := &keyStore{keys: map[string]string{}, byKey: map[string]string{}}
	l := link.New(link.Info{ID: "keys", Name: "Keys", Version: "1.0.0"})
	err := l.Resource("key", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, Import: true, NaturalKey: []string{"name"}, IdempotentCreate: true},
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
	if store.sawToken != 3 {
		t.Fatalf("the write-only value reached the handler's config %d times, want 3 (create, idempotent retry and update)", store.sawToken)
	}
	if len(store.keys) != 0 {
		t.Fatalf("%d keys left behind", len(store.keys))
	}
}

// A gateway that is not built on the SDK and echoes the write-only value
// must fail, naming the attribute but not printing the value.
func TestWriteOnlyEchoFails(t *testing.T) {
	for _, op := range []string{"/create", "/read", "/update", "/import", "/lookup", "/retry"} {
		t.Run(op, func(t *testing.T) {
			f, _ := keyLink(t)
			good := gateway.MustNew([]*link.Frozen{f})
			creates := 0
			echoed := false
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec := httptest.NewRecorder()
				good.ServeHTTP(rec, r)
				body := rec.Body.String()
				// "/retry" echoes on the second create only.
				echo := strings.HasSuffix(r.URL.Path, op)
				if op == "/retry" && strings.HasSuffix(r.URL.Path, "/create") {
					creates++
					echo = creates == 2
				}
				if echo && rec.Code == http.StatusOK {
					var m map[string]any
					if err := json.Unmarshal([]byte(body), &m); err != nil {
						t.Errorf("response is not JSON: %v", err)
					} else if st, ok := m["state"].(map[string]any); ok {
						st["token"] = secretValue
						echoed = true
						b, _ := json.Marshal(m)
						body = string(b)
					} else {
						t.Errorf("response has no state object on %s", r.URL.Path)
					}
				}
				for k, v := range rec.Header() {
					w.Header()[k] = v
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write([]byte(body))
			})
			rep := run(t, h, conformance.Config{Document: parsed(t, f), Fixtures: keyFixtures})
			if !echoed {
				t.Fatal("the test never injected the value")
			}
			found := false
			for _, r := range rep.Results {
				if r.Status != conformance.Fail {
					continue
				}
				if strings.Contains(r.Detail, secretValue) {
					t.Fatalf("report prints the write-only value: %s", r.Detail)
				}
				if strings.Contains(r.Name+r.Detail, secretValue) {
					t.Fatalf("report prints the write-only value: %s", r.Name)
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

// The suite deletes what it created, and the record it deletes with must not
// hold a write-only value. Here the create response echoes the token, so the
// create check fails; cleanup must still delete the instance, with prior.token
// null and the value never sent to the gateway.
func TestCleanupRecordHasNoWriteOnlyValue(t *testing.T) {
	f, store := keyLink(t)
	good := gateway.MustNew([]*link.Frozen{f})
	var mu sync.Mutex
	var deletes []string
	echoed := false
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if strings.HasSuffix(r.URL.Path, "/delete") {
			mu.Lock()
			deletes = append(deletes, string(body))
			mu.Unlock()
		}
		rec := httptest.NewRecorder()
		good.ServeHTTP(rec, r)
		out := rec.Body.Bytes()
		if strings.HasSuffix(r.URL.Path, "/create") && !echoed && rec.Code == http.StatusOK {
			var m map[string]any
			if err := json.Unmarshal(out, &m); err == nil {
				if st, ok := m["state"].(map[string]any); ok {
					st["token"] = secretValue
					echoed = true
					out, _ = json.Marshal(m)
				}
			}
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(out)
	})
	rep := run(t, h, conformance.Config{Document: parsed(t, f), Fixtures: keyFixtures})
	if !echoed {
		t.Fatal("the test never injected the value")
	}
	if !rep.Failed() {
		t.Fatal("a create response that echoes a write-only value must fail the run")
	}
	if len(store.keys) != 0 {
		t.Fatalf("%d keys left behind", len(store.keys))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(deletes) == 0 {
		t.Fatal("cleanup sent no delete request")
	}
	for _, body := range deletes {
		if strings.Contains(body, secretValue) {
			t.Fatal("a cleanup delete carries the write-only value")
		}
		var m struct {
			Prior map[string]any `json:"prior"`
		}
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			t.Fatalf("delete request is not JSON: %v", err)
		}
		if v, ok := m.Prior["token"]; !ok || v != nil {
			t.Fatalf("cleanup delete has prior.token %v (present %v), want null", v, ok)
		}
	}
	if strings.Contains(rep.String(), secretValue) {
		t.Fatal("the report prints the write-only value")
	}
}
