package provider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

const violationCanary = "canary-token-7f3a"

// violatingHandler stores what it is planned, except for the rewrite it
// applies to the result.
type violatingHandler struct {
	mu      sync.Mutex
	rewrite func(map[string]any)
}

func (h *violatingHandler) set(f func(map[string]any)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rewrite = f
}

func (h *violatingHandler) result(planned json.RawMessage) (any, error) {
	var m map[string]any
	if err := json.Unmarshal(planned, &m); err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rewrite != nil {
		h.rewrite(m)
	}
	return m, nil
}

func (h *violatingHandler) Create(_ context.Context, r *link.CreateRequest) (*link.CreateResponse, error) {
	m, err := h.result(r.Planned.JSON())
	return &link.CreateResponse{State: m}, err
}
func (h *violatingHandler) Read(_ context.Context, r *link.ReadRequest) (*link.ReadResponse, error) {
	return &link.ReadResponse{State: r.Prior}, nil
}
func (h *violatingHandler) Update(_ context.Context, r *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, err := h.result(r.Planned.JSON())
	return &link.UpdateResponse{State: m}, err
}
func (h *violatingHandler) Delete(context.Context, *link.DeleteRequest) error { return nil }

// A handler result that differs from the plan makes the gateway answer
// HTTP 500 with contract_violation, and the provider reports it with the
// nested pointer and values, never printing sensitive ones.
func TestAccContractViolationRoundTrip(t *testing.T) {
	h := &violatingHandler{}
	url, snap, cfg, recorded := violationSetup(t, h, nil)
	h.set(func(m map[string]any) { m["rules"].([]any)[0].(map[string]any)["priority"] = "high" })
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{
			{Config: providerBlock(url, "") + cfg, ExpectError: regexp.MustCompile(`contract_violation`)},
			{ // a whole collection differs: the sensitive token must not be printed
				PreConfig:   func() { h.set(func(m map[string]any) { m["rules"] = m["rules"].([]any)[:1] }) },
				Config:      providerBlock(url, "") + cfg,
				ExpectError: regexp.MustCompile(`contract_violation`),
			},
		},
	})
	seen := recorded(http.StatusInternalServerError)
	if len(seen) < 2 {
		t.Fatalf("expected two HTTP 500 responses, got %d", len(seen))
	}
	for _, b := range seen {
		if !strings.Contains(b, `"code":"contract_violation"`) {
			t.Errorf("500 body lacks contract_violation: %s", b)
		}
		if strings.Contains(b, violationCanary) {
			t.Errorf("sensitive value leaked in gateway response: %s", b)
		}
	}
	if !strings.Contains(seen[0], `/rules/0/priority`) || !strings.Contains(seen[0], `returned \"high\"`) {
		t.Errorf("first diagnostic lacks the nested pointer and value: %s", seen[0])
	}
}

// A gateway that does not check its own results (here, a proxy changing a
// create response) is caught by the provider, which attaches the diagnostic
// to the nested attribute and keeps the sensitive value out of it.
func TestAccProviderDetectsContractViolation(t *testing.T) {
	h := &violatingHandler{}
	tamper := func(body []byte) []byte {
		var m map[string]any
		if json.Unmarshal(body, &m) != nil {
			return body
		}
		st, ok := m["state"].(map[string]any)
		if !ok {
			return body
		}
		rules := st["rules"].([]any)
		rules[0].(map[string]any)["priority"] = "high"
		st["rules"] = rules[:1]
		out, _ := json.Marshal(m)
		return out
	}
	url, snap, cfg, _ := violationSetup(t, h, tamper)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{{
			Config: providerBlock(url, "") + cfg,
			// The collection differs (one rule dropped): the pointer is the
			// list and the printed rules hide every token.
			ExpectError: regexp.MustCompile(`(?s)changed a planned value.*/rules.*contract_violation`),
		}},
	})
}

// violationSetup serves a Link whose handler is h behind a recording proxy
// that can tamper with successful responses.
func violationSetup(t *testing.T, h *violatingHandler, tamper func([]byte) []byte) (url string, snap *snapshot.Snapshot, cfg string, recorded func(status int) []string) {
	t.Helper()
	l := link.New(link.Info{ID: "cv", Name: "CV", Version: "1.0.0"})
	if err := l.Resource("thing", schema.Resource{
		Identity: schema.Identity{Attributes: []string{"name"}},
		Attributes: map[string]*schema.Attribute{
			"name": {Type: schema.TypeString, Required: true},
			"rules": {Type: schema.TypeNested, Nesting: schema.NestingList, Optional: true, Attributes: map[string]*schema.Attribute{
				"priority": {Type: schema.TypeString, Optional: true},
				"token":    {Type: schema.TypeString, Optional: true, Sensitive: true},
			}},
		},
	}, h); err != nil {
		t.Fatal(err)
	}
	frozen, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	g := gateway.MustNew([]*link.Frozen{frozen})
	var mu sync.Mutex
	var recs []*httptest.ResponseRecorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, r)
		mu.Lock()
		recs = append(recs, rec)
		mu.Unlock()
		body := rec.Body.Bytes()
		if tamper != nil && rec.Code == http.StatusOK && strings.HasSuffix(r.URL.Path, "/create") {
			body = tamper(body)
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(rec.Code)
		_, _ = w.Write(body)
	}))
	plain := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	t.Cleanup(plain.Close)
	snap = loadSnapshot(t, fmt.Sprintf(`link "cv" { source = %q }`, fmt.Sprintf("%s/terralink/v1/links/%s/schema", plain.URL, frozen.ID())))
	cfg = `
resource "tl_cv_thing" "x" {
  name = "x"
  rules = [
    { priority = "low", token = "` + violationCanary + `" },
    { priority = "low", token = "other" },
  ]
}
`
	return srv.URL, snap, cfg, func(status int) []string {
		mu.Lock()
		defer mu.Unlock()
		var out []string
		for _, r := range recs {
			if r.Code == status {
				out = append(out, r.Body.String())
			}
		}
		return out
	}
}
