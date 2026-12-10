// Package examples shows how to mount a TerraLink gateway in popular Go web
// frameworks. Each mount is tested with the protocol conformance suite.
// Authentication is the service's own middleware; TerraLink adds none.
package examples

import (
	"context"
	"fmt"
	"sync"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Notes is a minimal Link used by the examples.
type Notes struct {
	mu    sync.Mutex
	next  int
	items map[string]map[string]any
}

// NewNotesLink freezes a Notes Link with an empty store.
func NewNotesLink() (*link.Frozen, error) {
	n := &Notes{items: map[string]map[string]any{}}
	l := link.New(link.Info{ID: "notes", Name: "Notes Link", Version: "1.0.0"})
	if err := l.Resource("note", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"id":   {Type: schema.TypeString, Computed: true, Stable: true},
			"name": {Type: schema.TypeString, Required: true, ReplaceOnChange: true},
			"body": {Type: schema.TypeString, Optional: true},
		},
	}, n); err != nil {
		return nil, err
	}
	return l.Freeze()
}

func (n *Notes) Create(_ context.Context, r *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := r.Planned.Map()
	n.mu.Lock()
	defer n.mu.Unlock()
	n.next++
	m["id"] = fmt.Sprintf("note-%d", n.next)
	n.items[m["id"].(string)] = m
	return &link.CreateResponse{State: m}, nil
}

func (n *Notes) Read(_ context.Context, r *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := r.Prior.String("id")
	return n.get(id)
}

func (n *Notes) get(id string) (*link.ReadResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if m, ok := n.items[id]; ok {
		return &link.ReadResponse{State: m}, nil
	}
	return nil, link.NotFound("note %s", id)
}

func (n *Notes) Update(_ context.Context, r *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, _ := r.Planned.Map()
	n.mu.Lock()
	defer n.mu.Unlock()
	n.items[m["id"].(string)] = m
	return &link.UpdateResponse{State: m}, nil
}

func (n *Notes) Delete(_ context.Context, r *link.DeleteRequest) error {
	id, _ := r.Prior.String("id")
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.items, id)
	return nil
}

func (n *Notes) Import(_ context.Context, r *link.ImportRequest) (*link.ImportResponse, error) {
	got, err := n.get(r.ID)
	if err != nil {
		return nil, err
	}
	return &link.ImportResponse{State: got.State}, nil
}
