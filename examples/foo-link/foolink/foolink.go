// Package foolink is Foo Link, the introductory Terralink reference Link.
//
// It manages "widgets": a resource with create, read, update, delete and
// import; a computed ID and creation time; a sensitive computed token; and a
// replacement-triggering region. A data source looks widgets up by ID.
//
// Storage is in memory. It exists to make the example self-contained and is
// NOT a production persistence layer: a real Link stores data in its
// service's database and must survive restarts.
package foolink

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Version is the Foo Link schema version.
const Version = "1.0.0"

// Regions accepted by Foo Link.
var Regions = []string{"eu-west", "us-east"}

// Widget is the stored representation. Its json tags match the attribute
// names of the schema, so it can be used directly as Terralink state.
type Widget struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Region    string            `json:"region"`
	Size      int64             `json:"size"`
	Tags      map[string]string `json:"tags"`
	CreatedAt string            `json:"created_at"`
	Token     string            `json:"token"`
}

// Store is an in-memory widget store, safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	widgets map[string]Widget
	now     func() time.Time
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{widgets: map[string]Widget{}, now: time.Now}
}

// Remove deletes a widget directly (used by tests to simulate drift).
func (s *Store) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.widgets, id)
}

// Get returns a widget directly (used by tests).
func (s *Store) Get(id string) (Widget, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.widgets[id]
	return w, ok
}

// SetName changes a widget behind Terraform's back (used by tests to
// simulate drift).
func (s *Store) SetName(id, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.widgets[id]; ok {
		w.Name = name
		s.widgets[id] = w
	}
}

// IDs returns stored widget ids, sorted.
func (s *Store) IDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.widgets))
	for id := range s.widgets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// widgetInput is the configurable part of a widget.
type widgetInput struct {
	Name   string            `json:"name"`
	Region string            `json:"region"`
	Size   int64             `json:"size"`
	Tags   map[string]string `json:"tags"`
}

// Create implements link.ResourceHandler.
func (s *Store) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	var in widgetInput
	if err := req.Planned.Decode(&in); err != nil {
		return nil, link.InvalidArgument("", "Malformed widget", err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.widgets {
		if w.Name == in.Name && w.Region == in.Region {
			return nil, link.InvalidArgument("/name", "Widget name already in use",
				fmt.Sprintf("A widget named %q already exists in %s (id %s). Import it instead of creating a duplicate.", in.Name, in.Region, w.ID))
		}
	}
	w := Widget{
		ID:        "wdg-" + randomHex(6),
		Name:      in.Name,
		Region:    in.Region,
		Size:      in.Size,
		Tags:      in.Tags,
		CreatedAt: s.now().UTC().Format(time.RFC3339),
		Token:     randomHex(16),
	}
	s.widgets[w.ID] = w
	return &link.CreateResponse{State: w}, nil
}

// Read implements link.ResourceHandler.
func (s *Store) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	w, ok := s.Get(id)
	if !ok {
		return nil, link.NotFound("widget %s does not exist", id)
	}
	return &link.ReadResponse{State: w}, nil
}

// Update implements link.ResourceHandler. Region is replace-on-change, so it
// never changes here.
func (s *Store) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	id, _ := req.Prior.String("id")
	var in widgetInput
	if err := req.Planned.Decode(&in); err != nil {
		return nil, link.InvalidArgument("", "Malformed widget", err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.widgets[id]
	if !ok {
		return nil, link.NotFound("widget %s does not exist", id)
	}
	w.Name, w.Size, w.Tags = in.Name, in.Size, in.Tags
	s.widgets[id] = w
	return &link.UpdateResponse{State: w}, nil
}

// Delete implements link.ResourceHandler. Deleting a missing widget succeeds.
func (s *Store) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	s.Remove(id)
	return nil
}

// Import implements link.Importer.
func (s *Store) Import(_ context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	w, ok := s.Get(req.ID)
	if !ok {
		return nil, link.NotFound("widget %s does not exist", req.ID)
	}
	return &link.ImportResponse{State: w}, nil
}

// Lookup is the widget data source.
type Lookup struct{ Store *Store }

// Read implements link.DataSourceHandler.
func (l Lookup) Read(_ context.Context, req *link.DataSourceReadRequest) (*link.DataSourceReadResponse, error) {
	id, _ := req.Config.String("id")
	w, ok := l.Store.Get(id)
	if !ok {
		return nil, link.InvalidArgument("/id", "Widget not found", fmt.Sprintf("No widget has id %q.", id))
	}
	return &link.DataSourceReadResponse{State: map[string]any{
		"id": w.ID, "name": w.Name, "region": w.Region, "size": w.Size, "tags": w.Tags, "created_at": w.CreatedAt,
	}}, nil
}

func ptr(v int64) *int64 { return &v }

// WidgetResource is the widget resource definition.
func WidgetResource() schema.Resource {
	return schema.Resource{
		Docs: schema.Docs{
			Summary:       "A Foo widget.",
			DescriptionMD: "Manages a **widget** in the Foo service. Changing `region` replaces the widget.",
			Category:      "Widgets",
			Examples: []schema.Example{{
				Title: "Basic widget",
				HCL: `resource "terralink_foo_widget" "example" {
  name   = "example"
  region = "eu-west"
  tags = {
    team = "platform"
  }
}
`,
			}},
			Notes: []schema.Note{{Kind: "warning", MD: "`token` is sensitive but, like every Terraform attribute, it is stored in state. Protect your state backend."}},
		},
		Identity: schema.Identity{
			Attributes:          []string{"id"},
			ImportIDDescription: "the widget ID, for example wdg-0123456789ab",
		},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"id": {Type: schema.TypeString, Computed: true, Stable: true, Description: "Widget ID assigned by Foo."},
			"name": {Type: schema.TypeString, Required: true, Description: "Display name, unique per region.",
				Validators: &schema.Validators{MinLength: ptr(1), MaxLength: ptr(64), Pattern: `^[a-z0-9][a-z0-9-]*$`}},
			"region": {Type: schema.TypeString, Required: true, ReplaceOnChange: true, Description: "Region the widget lives in. Changing it replaces the widget.",
				Validators: &schema.Validators{OneOf: Regions}},
			"size": {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(1), Description: "Capacity units.",
				Validators: &schema.Validators{Min: ptr(1), Max: ptr(100)}},
			"tags":       {Type: schema.TypeMap, Optional: true, Element: &schema.TypeSpec{Type: schema.TypeString}, Description: "Free-form labels."},
			"created_at": {Type: schema.TypeString, Computed: true, Stable: true, Description: "Creation time (RFC 3339)."},
			"token":      {Type: schema.TypeString, Computed: true, Stable: true, Sensitive: true, Description: "Access token generated for the widget."},
		},
	}
}

// WidgetDataSource is the widget lookup definition.
func WidgetDataSource() schema.DataSource {
	return schema.DataSource{
		Docs: schema.Docs{Summary: "Looks up a Foo widget by ID.", Category: "Widgets"},
		Attributes: map[string]*schema.Attribute{
			"id":         {Type: schema.TypeString, Required: true, Description: "Widget ID."},
			"name":       {Type: schema.TypeString, Computed: true, Description: "Display name."},
			"region":     {Type: schema.TypeString, Computed: true, Description: "Region."},
			"size":       {Type: schema.TypeInt64, Computed: true, Description: "Capacity units."},
			"tags":       {Type: schema.TypeMap, Computed: true, Element: &schema.TypeSpec{Type: schema.TypeString}, Description: "Labels."},
			"created_at": {Type: schema.TypeString, Computed: true, Description: "Creation time (RFC 3339)."},
		},
	}
}

// Info is Foo Link's identity and documentation.
func Info() link.Info {
	return link.Info{
		ID:          "foo",
		Name:        "Foo Link",
		Version:     Version,
		Summary:     "Manages widgets in the Foo service.",
		AuthNotesMD: "Send `Authorization: Bearer <token>` in the provider block `headers`. The reference gateway reads the expected token from `FOO_API_TOKEN`.",
	}
}

// New registers Foo Link's definitions and handlers and freezes them.
func New(store *Store) (*link.Frozen, error) {
	l := link.New(Info())
	if err := l.Resource("widget", WidgetResource(), store); err != nil {
		return nil, err
	}
	if err := l.DataSource("widget", WidgetDataSource(), Lookup{Store: store}); err != nil {
		return nil, err
	}
	return l.Freeze()
}
