// Package testlink is a tiny in-memory Link used by the SDK's own tests.
package testlink

import (
	"context"
	"fmt"
	"sync"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Widget is the stored model.
type Widget struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Region string `json:"region"`
	Size   int64  `json:"size"`
}

// Store is an in-memory widget store.
type Store struct {
	mu      sync.Mutex
	next    int
	widgets map[string]Widget
	// Mangle, when set, makes Create return a modified name (a consistency bug).
	Mangle bool
}

// NewStore returns an empty store.
func NewStore() *Store { return &Store{widgets: map[string]Widget{}} }

// Len returns how many widgets the store holds.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.widgets)
}

func (s *Store) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	var w Widget
	if err := req.Planned.Decode(&w); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	w.ID = fmt.Sprintf("w-%d", s.next)
	if s.Mangle {
		w.Name += "-mangled"
	}
	s.widgets[w.ID] = w
	return &link.CreateResponse{State: w}, nil
}

func (s *Store) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.widgets[id]
	if !ok {
		return nil, link.NotFound("widget %s not found", id)
	}
	return &link.ReadResponse{State: w}, nil
}

func (s *Store) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	var w Widget
	if err := req.Planned.Decode(&w); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.widgets[w.ID]; !ok {
		return nil, link.NotFound("widget %s not found", w.ID)
	}
	s.widgets[w.ID] = w
	return &link.UpdateResponse{State: w}, nil
}

func (s *Store) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.widgets, id)
	return nil
}

func (s *Store) Import(_ context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.widgets[req.ID]
	if !ok {
		return nil, link.NotFound("widget %s not found", req.ID)
	}
	return &link.ImportResponse{State: w}, nil
}

// Lookup is a data source handler over the same store.
type Lookup struct{ S *Store }

func (l Lookup) Read(_ context.Context, req *link.DataSourceReadRequest) (*link.DataSourceReadResponse, error) {
	id, _ := req.Config.String("id")
	l.S.mu.Lock()
	defer l.S.mu.Unlock()
	w, ok := l.S.widgets[id]
	if !ok {
		return nil, link.NotFound("widget %s not found", id)
	}
	return &link.DataSourceReadResponse{State: map[string]any{"id": w.ID, "name": w.Name}}, nil
}

// WidgetSchema is the widget resource definition.
func WidgetSchema() schema.Resource {
	one, hundred := int64(1), int64(100)
	return schema.Resource{
		Docs:      schema.Docs{Summary: "A widget."},
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"id":     {Type: schema.TypeString, Computed: true, Stable: true},
			"name":   {Type: schema.TypeString, Required: true},
			"region": {Type: schema.TypeString, Required: true, ReplaceOnChange: true},
			"size":   {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(1), Validators: &schema.Validators{Min: &one, Max: &hundred}},
		},
	}
}

// New builds an unfrozen test Link.
func New(version string, s *Store) *link.Link {
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: version})
	_ = l.Resource("widget", WidgetSchema(), s)
	_ = l.DataSource("widget", schema.DataSource{Attributes: map[string]*schema.Attribute{
		"id":   {Type: schema.TypeString, Required: true},
		"name": {Type: schema.TypeString, Computed: true},
	}}, Lookup{S: s})
	return l
}
