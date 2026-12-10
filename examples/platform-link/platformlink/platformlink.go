// Package platformlink is Platform Link, the advanced Terralink reference
// Link. Where Foo Link is minimal, Platform Link exercises the full schema
// surface: nested attributes in every nesting mode, lists, sets, maps,
// objects, arbitrary-precision numbers, defaults of every kind, sensitive
// and deprecated attributes, enum documentation, idempotent creates and
// optimistic concurrency through private state.
//
// Storage is in memory: a reference, not a production persistence layer.
package platformlink

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Version is the Platform Link schema version.
const Version = "1.0.0"

// record is one stored service: its full state plus a revision used for
// optimistic concurrency.
type record struct {
	state    map[string]any
	revision int
}

// Store is an in-memory service store, safe for concurrent use.
type Store struct {
	mu       sync.Mutex
	services map[string]*record
	byKey    map[string]string // idempotency key -> id
	creates  int
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{services: map[string]*record{}, byKey: map[string]string{}}
}

// Creates returns how many services were actually created (used by tests
// to prove idempotent retries do not duplicate).
func (s *Store) Creates() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.creates
}

// IDs returns stored service ids, sorted.
func (s *Store) IDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.services))
	for id := range s.services {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Get returns a copy of a stored service's state.
func (s *Store) Get(id string) (map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.services[id]
	if !ok {
		return nil, false
	}
	return clone(r.state), true
}

// Mutate changes a stored service behind Terraform's back (drift) and
// bumps its revision.
func (s *Store) Mutate(id string, f func(state map[string]any)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.services[id]; ok {
		f(r.state)
		r.revision++
	}
}

func clone(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	_ = d.Decode(&out)
	return out
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// private is the opaque per-object data Terralink stores for the Link.
type private struct {
	Revision int `json:"revision"`
}

func privateOf(raw json.RawMessage) (private, bool) {
	var p private
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return p, false
	}
	return p, true
}

// status is computed by the service.
func status(state map[string]any) map[string]any {
	replicas := int64(0)
	if n, ok := state["replicas"].(json.Number); ok {
		replicas, _ = n.Int64()
	}
	return map[string]any{"phase": "running", "ready_replicas": replicas}
}

// Create implements link.ResourceHandler. Creates are idempotent: a retried
// request with the same Idempotency-Key returns the original service.
func (s *Store) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	planned, err := req.Planned.Map()
	if err != nil {
		return nil, link.InvalidArgument("", "Malformed service", err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.IdempotencyKey != "" {
		if id, ok := s.byKey[req.IdempotencyKey]; ok {
			r := s.services[id]
			return &link.CreateResponse{State: clone(r.state), Private: private{Revision: r.revision}}, nil
		}
	}
	for _, r := range s.services {
		if r.state["name"] == planned["name"] {
			return nil, link.Conflict("Service name already in use").AtPath("/name").
				WithDetail("A service named %v already exists (id %v). Import it instead.", planned["name"], r.state["id"])
		}
	}
	state := clone(planned)
	state["id"] = "svc-" + randomHex(6)
	state["api_key"] = "pk_" + randomHex(16)
	state["status"] = status(state)
	s.services[state["id"].(string)] = &record{state: state, revision: 1}
	if req.IdempotencyKey != "" {
		s.byKey[req.IdempotencyKey] = state["id"].(string)
	}
	s.creates++
	return &link.CreateResponse{State: clone(state), Private: private{Revision: 1}}, nil
}

// Read implements link.ResourceHandler.
func (s *Store) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.services[id]
	if !ok {
		return nil, link.NotFound("service %s does not exist", id)
	}
	return &link.ReadResponse{State: clone(r.state), Private: private{Revision: r.revision}}, nil
}

// Update implements link.ResourceHandler with optimistic concurrency: the
// revision Terraform last saw (from private state) must still be current.
// After a refresh Terraform sees the latest revision, so plain drift is
// corrected; a write racing with another writer is rejected.
func (s *Store) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	id, _ := req.Prior.String("id")
	planned, err := req.Planned.Map()
	if err != nil {
		return nil, link.InvalidArgument("", "Malformed service", err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.services[id]
	if !ok {
		return nil, link.NotFound("service %s does not exist", id)
	}
	if p, ok := privateOf(req.Private); ok && p.Revision != r.revision {
		return nil, link.Conflict("Service changed concurrently").
			WithDetail("Service %s is at revision %d, but this plan was made against revision %d. Run terraform plan again.", id, r.revision, p.Revision)
	}
	state := clone(planned)
	state["id"] = id
	state["api_key"] = r.state["api_key"]
	state["status"] = status(state)
	r.state = state
	r.revision++
	return &link.UpdateResponse{State: clone(state), Private: private{Revision: r.revision}}, nil
}

// Delete implements link.ResourceHandler.
func (s *Store) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.services, id)
	for k, v := range s.byKey {
		if v == id {
			delete(s.byKey, k)
		}
	}
	return nil
}

// Import implements link.Importer.
func (s *Store) Import(_ context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.services[req.ID]
	if !ok {
		return nil, link.NotFound("service %s does not exist", req.ID)
	}
	return &link.ImportResponse{State: clone(r.state), Private: private{Revision: r.revision}}, nil
}

// Lookup is the service data source (by name).
type Lookup struct{ Store *Store }

// Read implements link.DataSourceHandler.
func (l Lookup) Read(_ context.Context, req *link.DataSourceReadRequest) (*link.DataSourceReadResponse, error) {
	name, _ := req.Config.String("name")
	l.Store.mu.Lock()
	defer l.Store.mu.Unlock()
	for _, r := range l.Store.services {
		if r.state["name"] == name {
			return &link.DataSourceReadResponse{State: map[string]any{
				"name": name, "id": r.state["id"], "replicas": r.state["replicas"], "cpu": r.state["cpu"],
				"labels": r.state["labels"], "status": r.state["status"],
			}}, nil
		}
	}
	return nil, link.InvalidArgument("/name", "Service not found", fmt.Sprintf("No service is named %q.", name))
}

func i64(v int64) *int64 { return &v }

func str(t string) *schema.TypeSpec { return &schema.TypeSpec{Type: t} }

// ServiceResource is the service resource definition.
func ServiceResource() schema.Resource {
	return schema.Resource{
		Docs: schema.Docs{
			Summary:       "A deployed service on the platform.",
			DescriptionMD: "Deploys a **service**: a container with replicas, volumes, network exposure and labels.",
			Category:      "Compute",
			Examples: []schema.Example{{Title: "Web service", HCL: `resource "terralink_platform_service" "web" {
  name     = "web"
  replicas = 3
  container = {
    image = "nginx:1.27"
  }
}
`}},
		},
		Identity:  schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the service ID, for example svc-0123456789ab"},
		Lifecycle: schema.Lifecycle{Update: true, Import: true, IdempotentCreate: true},
		Attributes: map[string]*schema.Attribute{
			"id":   {Type: schema.TypeString, Computed: true, Stable: true, Description: "Service ID."},
			"name": {Type: schema.TypeString, Required: true, ReplaceOnChange: true, Description: "Unique service name. Changing it replaces the service.", Validators: &schema.Validators{Pattern: `^[a-z][a-z0-9-]{0,62}$`}},
			"tier": {Type: schema.TypeString, Optional: true, Computed: true, Default: "standard", Description: "Service tier.",
				Validators: &schema.Validators{OneOf: []string{"standard", "premium"}, OneOfDocs: map[string]string{"standard": "Shared hosts.", "premium": "Dedicated hosts."}}},
			"replicas":      {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(2), Validators: &schema.Validators{Min: i64(0), Max: i64(50)}, Description: "Number of replicas."},
			"cpu":           {Type: schema.TypeNumber, Optional: true, Computed: true, Default: "0.25", Description: "CPU cores per replica (arbitrary precision)."},
			"public":        {Type: schema.TypeBool, Optional: true, Computed: true, Default: false, Description: "Expose the service publicly."},
			"labels":        {Type: schema.TypeMap, Element: str(schema.TypeString), Optional: true, Description: "Labels."},
			"ports":         {Type: schema.TypeList, Element: str(schema.TypeInt64), Optional: true, Validators: &schema.Validators{MinItems: i64(1), MaxItems: i64(8)}, Description: "Exposed ports, in order."},
			"allowed_cidrs": {Type: schema.TypeSet, Element: str(schema.TypeString), Optional: true, Description: "CIDR ranges allowed to connect."},
			"owner": {Type: schema.TypeObject, Optional: true, Description: "Owning team.",
				Fields: map[string]*schema.TypeSpec{"team": str(schema.TypeString), "email": str(schema.TypeString)}},
			"container": {Type: schema.TypeNested, Nesting: schema.NestingSingle, Required: true, Description: "Container specification.",
				Attributes: map[string]*schema.Attribute{
					"image":      {Type: schema.TypeString, Required: true, Description: "Image reference."},
					"command":    {Type: schema.TypeList, Element: str(schema.TypeString), Optional: true, Description: "Command override."},
					"env":        {Type: schema.TypeMap, Element: str(schema.TypeString), Optional: true, Description: "Environment variables."},
					"secret_env": {Type: schema.TypeMap, Element: str(schema.TypeString), Optional: true, Sensitive: true, Description: "Secret environment variables (stored in state)."},
				}},
			"volume": {Type: schema.TypeNested, Nesting: schema.NestingList, Optional: true, Description: "Mounted volumes.",
				Attributes: map[string]*schema.Attribute{
					"name":       {Type: schema.TypeString, Required: true},
					"size_gb":    {Type: schema.TypeInt64, Required: true, Validators: &schema.Validators{Min: i64(1)}},
					"mount_path": {Type: schema.TypeString, Required: true},
					"read_only":  {Type: schema.TypeBool, Optional: true, Computed: true, Default: false},
				}},
			"health_check": {Type: schema.TypeNested, Nesting: schema.NestingSet, Optional: true, Description: "Health checks (unordered).",
				Attributes: map[string]*schema.Attribute{
					"path":     {Type: schema.TypeString, Required: true},
					"interval": {Type: schema.TypeInt64, Optional: true},
				}},
			"route": {Type: schema.TypeNested, Nesting: schema.NestingMap, Optional: true, Description: "Routes by host name.",
				Attributes: map[string]*schema.Attribute{
					"path_prefix": {Type: schema.TypeString, Required: true},
					"weight":      {Type: schema.TypeInt64, Optional: true},
				}},
			"legacy_mode": {Type: schema.TypeBool, Optional: true, Description: "Old runtime compatibility.",
				Deprecation: &schema.Deprecation{Message: "legacy_mode has no effect", Since: "1.0.0", Replacement: "remove the attribute"}},
			"status": {Type: schema.TypeObject, Computed: true, Description: "Runtime status reported by the platform.",
				Fields: map[string]*schema.TypeSpec{"phase": str(schema.TypeString), "ready_replicas": str(schema.TypeInt64)}},
			"api_key": {Type: schema.TypeString, Computed: true, Stable: true, Sensitive: true, Description: "API key generated for the service."},
		},
	}
}

// ServiceDataSource looks a service up by name.
func ServiceDataSource() schema.DataSource {
	return schema.DataSource{
		Docs: schema.Docs{Summary: "Looks up a service by name.", Category: "Compute"},
		Attributes: map[string]*schema.Attribute{
			"name":     {Type: schema.TypeString, Required: true},
			"id":       {Type: schema.TypeString, Computed: true},
			"replicas": {Type: schema.TypeInt64, Computed: true},
			"cpu":      {Type: schema.TypeNumber, Computed: true},
			"labels":   {Type: schema.TypeMap, Element: str(schema.TypeString), Computed: true},
			"status": {Type: schema.TypeObject, Computed: true,
				Fields: map[string]*schema.TypeSpec{"phase": str(schema.TypeString), "ready_replicas": str(schema.TypeInt64)}},
		},
	}
}

// Info is Platform Link's identity and documentation.
func Info() link.Info {
	return link.Info{
		ID:          "platform",
		Name:        "Platform Link",
		Version:     Version,
		Summary:     "Deploys services on the platform.",
		AuthNotesMD: "Send `X-Api-Key: <key>` in the provider block `headers`. The reference gateway reads the expected key from `PLATFORM_API_KEY`.",
	}
}

// New registers Platform Link and freezes it.
func New(store *Store) (*link.Frozen, error) {
	l := link.New(Info())
	if err := l.Resource("service", ServiceResource(), store); err != nil {
		return nil, err
	}
	if err := l.DataSource("service", ServiceDataSource(), Lookup{Store: store}); err != nil {
		return nil, err
	}
	return l.Freeze()
}
