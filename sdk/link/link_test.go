package link_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/internal/testlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func freeze(t *testing.T, s *testlink.Store) *link.Frozen {
	t.Helper()
	f, err := testlink.New("1.0.0", s).Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRegistrationAfterFreezeFails(t *testing.T) {
	s := testlink.NewStore()
	l := testlink.New("1.0.0", s)
	if _, err := l.Freeze(); err != nil {
		t.Fatal(err)
	}
	if err := l.Resource("other", testlink.WidgetSchema(), s); !errors.Is(err, link.ErrFrozen) {
		t.Fatalf("Resource after Freeze = %v, want ErrFrozen", err)
	}
	if err := l.DataSource("other", schema.DataSource{}, testlink.Lookup{S: s}); !errors.Is(err, link.ErrFrozen) {
		t.Fatalf("DataSource after Freeze = %v, want ErrFrozen", err)
	}
	if err := l.HandleResource("widget", s); !errors.Is(err, link.ErrFrozen) {
		t.Fatalf("HandleResource after Freeze = %v, want ErrFrozen", err)
	}
	if _, err := l.Freeze(); !errors.Is(err, link.ErrFrozen) {
		t.Fatalf("second Freeze = %v, want ErrFrozen", err)
	}
}

// Mutating the definition passed to Resource, or the copies returned by a
// Frozen, must not change the frozen contract.
func TestFrozenContractCannotBeMutated(t *testing.T) {
	s := testlink.NewStore()
	def := testlink.WidgetSchema()
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})
	if err := l.Resource("widget", def, s); err != nil {
		t.Fatal(err)
	}
	def.Attributes["name"].Description = "mutated before freeze"
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	digest, canonical := f.Digest(), f.Canonical()

	def.Attributes["evil"] = &schema.Attribute{Type: schema.TypeString, Optional: true}
	doc := f.Document()
	doc.Resources["widget"].Attributes["name"].Required = false
	doc.Resources["injected"] = &schema.Resource{}
	c := f.Canonical()
	c[0] = 'X'

	if f.Digest() != digest || !bytes.Equal(f.Canonical(), canonical) {
		t.Fatal("frozen contract changed")
	}
	if f.Document().Resources["widget"].Attributes["name"].Description != "" {
		t.Fatal("definition was not copied at registration")
	}
	if len(f.ResourceTypes()) != 1 {
		t.Fatal("resource types changed")
	}
}

func TestFreezeRejectsInvalidDefinitions(t *testing.T) {
	s := testlink.NewStore()
	l := link.New(link.Info{ID: "Bad_ID", Name: "x", Version: "1.0.0"})
	_ = l.Resource("widget", testlink.WidgetSchema(), s)
	if _, err := l.Freeze(); err == nil || !strings.Contains(err.Error(), "link.id") {
		t.Fatalf("expected link.id validation error, got %v", err)
	}

	// Import declared but handler lacks Import.
	l = link.New(link.Info{ID: "foo", Name: "x", Version: "1.0.0"})
	_ = l.Resource("widget", testlink.WidgetSchema(), struct{ link.ResourceHandler }{s})
	if _, err := l.Freeze(); err == nil || !strings.Contains(err.Error(), "Importer") {
		t.Fatalf("expected Importer error, got %v", err)
	}
}

func TestDeterministicExportAndDigest(t *testing.T) {
	f1 := freeze(t, testlink.NewStore())
	f2 := freeze(t, testlink.NewStore())
	if f1.Digest() != f2.Digest() || !bytes.Equal(f1.Pretty(), f2.Pretty()) {
		t.Fatal("same definitions produced different contracts")
	}
	path := filepath.Join(t.TempDir(), "out", "foo.json")
	if err := f1.ExportFile(path); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := schema.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if p.Digest != f1.Digest() || !bytes.Equal(b, f1.Pretty()) {
		t.Fatal("exported file does not match the frozen contract")
	}
	// Loading the exported file and attaching handlers yields the same contract.
	l, err := link.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	s := testlink.NewStore()
	_ = l.HandleResource("widget", s)
	_ = l.HandleDataSource("widget", testlink.Lookup{S: s})
	f3, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	if f3.Digest() != f1.Digest() {
		t.Fatal("Load+Freeze changed the digest")
	}
}

func TestLifecycleThroughHarness(t *testing.T) {
	s := testlink.NewStore()
	h := linktest.New(t, freeze(t, s))
	st := h.Create("widget", map[string]any{"name": "a", "region": "eu"})
	if st.Values["id"] != "w-1" || st.Values["size"] == nil {
		t.Fatalf("unexpected state %v", st.Values)
	}
	st = h.Update("widget", st, map[string]any{"name": "b", "region": "eu"})
	if st.Values["name"] != "b" {
		t.Fatalf("update did not apply: %v", st.Values)
	}
	if got := h.Import("widget", "w-1"); got.Values["name"] != "b" {
		t.Fatalf("import returned %v", got.Values)
	}
	ds, err := h.ReadDataSource("widget", map[string]any{"id": "w-1"})
	if err != nil || ds["name"] != "b" {
		t.Fatalf("data source = %v, %v", ds, err)
	}
	h.Delete("widget", st)
	if h.Read("widget", st) != nil {
		t.Fatal("read after delete should report not found")
	}
	h.Delete("widget", st) // deleting a missing instance succeeds
}

func TestHandlerChangingPlannedValueIsRejected(t *testing.T) {
	s := testlink.NewStore()
	s.Mangle = true
	h := linktest.New(t, freeze(t, s))
	_, err := h.TryCreate("widget", map[string]any{"name": "a", "region": "eu"})
	if err == nil || !strings.Contains(err.Error(), `changed a planned value: attribute "name"`) {
		t.Fatalf("expected consistency error, got %v", err)
	}
}

func TestWrongContractIsIncompatible(t *testing.T) {
	f := freeze(t, testlink.NewStore())
	req := &protocol.ResourceRequest{Protocol: "1", Contract: protocol.Contract{Link: "foo", Digest: "sha256:00"}, ImportID: "x"}
	_, err := f.ServeResource(context.Background(), "widget", protocol.OpImport, req)
	var e *link.Error
	if !errors.As(err, &e) || e.Code != protocol.CodeIncompatibleContract {
		t.Fatalf("expected incompatible_contract, got %v", err)
	}
}

func TestConcurrentOperations(t *testing.T) {
	s := testlink.NewStore()
	h := linktest.New(t, freeze(t, s))
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := h.Create("widget", map[string]any{"name": "n", "region": "eu"})
			h.Read("widget", st)
			h.Delete("widget", st)
		}()
	}
	wg.Wait()
}

// linktest plans keep_prior attributes like the provider does.
func TestLinktestPlansKeepPrior(t *testing.T) {
	s := testlink.NewStore()
	def := testlink.WidgetSchema()
	def.Attributes["tier"] = &schema.Attribute{Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{}}
	def.Attributes["slug"] = &schema.Attribute{Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"name"}}}
	def.Attributes["revision"] = &schema.Attribute{Type: schema.TypeInt64, Computed: true}
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})
	if err := l.Resource("widget", def, s); err != nil {
		t.Fatal(err)
	}
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	h := linktest.New(t, f)
	prior := &linktest.State{Values: map[string]any{"id": "w1", "name": "a", "region": "eu", "size": 1, "tier": "gold", "slug": "a", "revision": 3}}

	planned, unknown := h.Plan("widget", map[string]any{"name": "a", "region": "eu", "size": 2}, prior)
	if planned["tier"] != "gold" || planned["slug"] != "a" || !slices.Equal(unknown, []string{"/revision"}) {
		t.Errorf("unrelated change: planned %v, unknown %v", planned, unknown)
	}
	planned, unknown = h.Plan("widget", map[string]any{"name": "b", "region": "eu"}, prior)
	if planned["tier"] != "gold" || !slices.Contains(unknown, "/slug") {
		t.Errorf("rename: planned %v, unknown %v", planned, unknown)
	}
	planned, _ = h.Plan("widget", map[string]any{"name": "a", "region": "eu", "size": 2, "tier": "silver"}, prior)
	if planned["tier"] != "silver" {
		t.Errorf("configured value: planned %v", planned)
	}
	_, unknown = h.Plan("widget", map[string]any{"name": "a", "region": "eu"}, nil)
	if !slices.Contains(unknown, "/tier") || !slices.Contains(unknown, "/slug") {
		t.Errorf("create: unknown %v", unknown)
	}
}
