// Package linktest provides test helpers for Link authors.
//
// Harness drives a frozen Link through the same envelopes the TerraLink
// provider sends, including planning rules (defaults, unknown computed
// values, stable values), without a network or Terraform:
//
//	h := linktest.New(t, frozen)
//	state := h.Create("widget", map[string]any{"name": "a", "region": "eu"})
//	state = h.Read("widget", state)
//	state = h.Update("widget", state, map[string]any{"name": "b", "region": "eu"})
//	h.Delete("widget", state)
//
// Server additionally serves the Link over HTTP with package gateway.
package linktest

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

// State is the result of a resource operation: attribute values plus the
// opaque private data the provider would store.
type State struct {
	Values  map[string]any
	Private json.RawMessage
}

// Harness calls a frozen Link in-process.
type Harness struct {
	t      testing.TB
	frozen *link.Frozen
	doc    *schema.Document
	ctx    context.Context
}

// New creates a harness for a frozen Link.
func New(t testing.TB, frozen *link.Frozen) *Harness {
	t.Helper()
	return &Harness{t: t, frozen: frozen, doc: frozen.Document(), ctx: context.Background()}
}

// WithContext returns a copy of the harness that uses ctx for calls.
func (h *Harness) WithContext(ctx context.Context) *Harness {
	cp := *h
	cp.ctx = ctx
	return &cp
}

func (h *Harness) resource(typeID string) *schema.Resource {
	h.t.Helper()
	r, ok := h.doc.Resources[typeID]
	if !ok {
		h.t.Fatalf("linktest: resource %q is not defined", typeID)
	}
	return r
}

func (h *Harness) request(cfg, planned, prior map[string]any, unknown []string, private json.RawMessage) *protocol.ResourceRequest {
	return &protocol.ResourceRequest{
		Protocol:     protocol.Version,
		Contract:     h.frozen.Contract(),
		RequestID:    "linktest",
		Config:       marshal(h.t, cfg),
		Planned:      marshal(h.t, planned),
		Prior:        marshal(h.t, prior),
		UnknownPaths: unknown,
		Private:      private,
	}
}

// Plan computes the planned state for config (and optional prior state) the
// way the TerraLink provider does: configured values win, defaults fill
// unset optional+computed attributes, stable computed values are carried
// over from prior state, keep_prior values too while their unless_changed
// attributes are unchanged, and other computed values become unknown.
func (h *Harness) Plan(typeID string, config map[string]any, prior *State) (planned map[string]any, unknown []string) {
	h.t.Helper()
	r := h.resource(typeID)
	planned = map[string]any{}
	unchanged := prior != nil && sameConfig(r, config, prior.Values)
	for name, a := range r.Attributes {
		cv, set := config[name]
		switch {
		case a.WriteOnly:
			planned[name] = nil // configuration only; never planned or stored
		case set && cv != nil:
			planned[name] = cv
		case a.Default != nil:
			planned[name] = defaultWire(a)
		case a.Computed && prior != nil && (a.Stable || unchanged):
			planned[name] = prior.Values[name]
		case a.Computed:
			unknown = append(unknown, "/"+name)
		default:
			planned[name] = nil
		}
	}
	if prior != nil {
		unknown = keepPrior(r, config, planned, prior.Values, unknown)
	}
	return planned, unknown
}

// keepPrior applies keep_prior to an update plan, in dependency order: an
// unconfigured, unknown keep_prior attribute takes its prior value when
// every unless_changed attribute is known and equal to its prior value.
func keepPrior(r *schema.Resource, config, planned, prior map[string]any, unknown []string) []string {
	isUnknown := func(name string) bool { return slices.Contains(unknown, "/"+name) }
outer:
	for _, name := range schema.KeepPriorOrder(r.Attributes) {
		if v, set := config[name]; (set && v != nil) || !isUnknown(name) {
			continue
		}
		for _, dep := range r.Attributes[name].KeepPrior.UnlessChanged {
			if isUnknown(dep) || !jsonEqual(planned[dep], prior[dep]) {
				continue outer
			}
		}
		planned[name] = prior[name]
		unknown = slices.DeleteFunc(unknown, func(p string) bool { return p == "/"+name })
	}
	return unknown
}

// sameConfig reports whether the configurable values that would be planned
// (configured value, else default) equal prior state. When nothing
// changes, computed values keep their prior values; otherwise Terraform
// marks non-stable computed values unknown.
func sameConfig(r *schema.Resource, config, prior map[string]any) bool {
	for name, a := range r.Attributes {
		if !a.Required && !a.Optional {
			continue
		}
		want, set := config[name]
		switch {
		case set && want != nil:
		case a.Default != nil:
			want = defaultWire(a)
		case a.Computed:
			continue // unset optional+computed: the service decides
		}
		if !jsonEqual(want, prior[name]) {
			return false
		}
	}
	return true
}

// jsonEqual compares values by their canonical JSON encoding, so numbers
// decoded as json.Number compare equal to Go integers.
func jsonEqual(a, b any) bool {
	ca, err1 := canonical(a)
	cb, err2 := canonical(b)
	return err1 == nil && err2 == nil && ca == cb
}

func canonical(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	c, _, err := schema.CanonicalJSON(raw)
	return string(c), err
}

func defaultWire(a *schema.Attribute) any {
	if a.Type == schema.TypeNumber {
		if s, ok := a.Default.(string); ok {
			return json.Number(s)
		}
	}
	return a.Default
}

// Create plans and creates an instance, failing the test on error.
func (h *Harness) Create(typeID string, config map[string]any) *State {
	h.t.Helper()
	s, err := h.TryCreate(typeID, config)
	if err != nil {
		h.t.Fatalf("linktest: create %s: %v", typeID, err)
	}
	return s
}

// TryCreate is Create returning the error.
func (h *Harness) TryCreate(typeID string, config map[string]any) (*State, error) {
	h.t.Helper()
	planned, unknown := h.Plan(typeID, config, nil)
	resp, err := h.frozen.ServeResource(h.ctx, typeID, protocol.OpCreate, h.request(config, planned, nil, unknown, nil))
	return h.state(resp, err)
}

// Read refreshes an instance. It returns nil if the Link reports not_found.
func (h *Harness) Read(typeID string, prior *State) *State {
	h.t.Helper()
	s, err := h.TryRead(typeID, prior)
	if link.IsNotFound(err) {
		return nil
	}
	if err != nil {
		h.t.Fatalf("linktest: read %s: %v", typeID, err)
	}
	return s
}

// TryRead is Read returning the error (including not_found).
func (h *Harness) TryRead(typeID string, prior *State) (*State, error) {
	h.t.Helper()
	resp, err := h.frozen.ServeResource(h.ctx, typeID, protocol.OpRead, h.request(nil, nil, prior.Values, nil, prior.Private))
	return h.state(resp, err)
}

// Update plans and applies a configuration change in place.
func (h *Harness) Update(typeID string, prior *State, config map[string]any) *State {
	h.t.Helper()
	s, err := h.TryUpdate(typeID, prior, config)
	if err != nil {
		h.t.Fatalf("linktest: update %s: %v", typeID, err)
	}
	return s
}

// TryUpdate is Update returning the error.
func (h *Harness) TryUpdate(typeID string, prior *State, config map[string]any) (*State, error) {
	h.t.Helper()
	planned, unknown := h.Plan(typeID, config, prior)
	resp, err := h.frozen.ServeResource(h.ctx, typeID, protocol.OpUpdate, h.request(config, planned, prior.Values, unknown, prior.Private))
	return h.state(resp, err)
}

// Delete deletes an instance.
func (h *Harness) Delete(typeID string, prior *State) {
	h.t.Helper()
	if _, err := h.frozen.ServeResource(h.ctx, typeID, protocol.OpDelete, h.request(nil, nil, prior.Values, nil, prior.Private)); err != nil {
		h.t.Fatalf("linktest: delete %s: %v", typeID, err)
	}
}

// Import resolves an import ID into state.
func (h *Harness) Import(typeID, id string) *State {
	h.t.Helper()
	req := h.request(nil, nil, nil, nil, nil)
	req.ImportID = id
	s, err := h.state(h.frozen.ServeResource(h.ctx, typeID, protocol.OpImport, req))
	if err != nil {
		h.t.Fatalf("linktest: import %s %q: %v", typeID, id, err)
	}
	return s
}

// ReadDataSource reads a data source.
func (h *Harness) ReadDataSource(typeID string, config map[string]any) (map[string]any, error) {
	h.t.Helper()
	resp, err := h.frozen.ServeDataSource(h.ctx, typeID, &protocol.DataSourceRequest{
		Protocol: protocol.Version, Contract: h.frozen.Contract(), RequestID: "linktest", Config: marshal(h.t, config),
	})
	if err != nil {
		return nil, err
	}
	o, err := value.FromJSON(resp.State, nil)
	if err != nil {
		return nil, err
	}
	return o.Map()
}

func (h *Harness) state(resp *protocol.ResourceResponse, err error) (*State, error) {
	if err != nil {
		return nil, err
	}
	o, err := value.FromJSON(resp.State, nil)
	if err != nil {
		return nil, err
	}
	m, err := o.Map()
	if err != nil {
		return nil, err
	}
	return &State{Values: m, Private: resp.Private}, nil
}

func marshal(t testing.TB, m map[string]any) json.RawMessage {
	t.Helper()
	if m == nil {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("linktest: marshal: %v", err)
	}
	return b
}

// Server serves frozen Links over HTTP for the duration of the test and
// returns the base URL.
func Server(t testing.TB, links ...*link.Frozen) string {
	t.Helper()
	g, err := gateway.New(links)
	if err != nil {
		t.Fatalf("linktest: %v", err)
	}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return strings.TrimSuffix(srv.URL, "/")
}
