// Package opslink is a test-only Link exercising asynchronous operations,
// natural-key recovery and eventual consistency.
package opslink

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

// Store backs the test-only "ops" Link, which exercises asynchronous
// operations, natural-key recovery and eventual consistency.
// Store backs the Ops Link.
type Store struct {
	mu sync.Mutex
	// jobs: id -> state; ops: operation id -> remaining polls (-1 = never)
	jobs      map[string]map[string]any
	ops       map[string]*jobOp
	nextID    int
	pollsLeft int
	// buckets: name -> state (names are unique: the natural key)
	buckets       map[string]map[string]any
	bucketCreates int
	// records become visible to reads only after visibleAfter.
	records      map[string]record
	visibleAfter time.Duration
	secrets      map[string]map[string]any
	// profiles: id -> state; breakTier makes updates change an unconfigured tier.
	profiles  map[string]map[string]any
	breakTier bool
	// attachments: id -> state; delete only detaches, so entries stay.
	attachments map[string]map[string]any
	attached    map[string]bool
	// mounts: id -> state; delete only detaches, so entries stay.
	mounts map[string]map[string]any
	// hooks: id -> url. The service returns a hook's signing secret only
	// when it issues one and does not know the configured secret_version.
	hooks   map[string]string
	secretN int
}

type record struct {
	visibleAt time.Time
	state     map[string]any
}

type jobOp struct {
	id, op string
	left   int
	state  map[string]any
}

// NewStore returns an empty store; operations finish after two polls.
func NewStore() *Store {
	return &Store{hooks: map[string]string{}, profiles: map[string]map[string]any{}, attachments: map[string]map[string]any{}, attached: map[string]bool{}, mounts: map[string]map[string]any{}, secrets: map[string]map[string]any{}, jobs: map[string]map[string]any{}, ops: map[string]*jobOp{}, buckets: map[string]map[string]any{}, records: map[string]record{}, pollsLeft: 2}
}

// SetPollsLeft sets how many polls new operations stay pending (-1 = until FinishAll).
func (s *Store) SetPollsLeft(n int) { s.mu.Lock(); s.pollsLeft = n; s.mu.Unlock() }

// FinishAll makes every running operation complete on its next poll.
func (s *Store) FinishAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, op := range s.ops {
		op.left = 0
	}
}

func (s *Store) newID(prefix string) string {
	s.nextID++
	return fmt.Sprintf("%s-%d", prefix, s.nextID)
}

// --- job: lifecycle.async ---

type jobs struct{ s *Store }

func (j jobs) start(op string, state map[string]any) *link.PendingError {
	opID := j.s.newID("op")
	j.s.ops[opID] = &jobOp{id: state["id"].(string), op: op, left: j.s.pollsLeft, state: state}
	return link.Pending(opID).WithState(map[string]any{"id": state["id"], "status": "running"}).WithMessage("%s queued", op)
}

func (j jobs) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := req.Planned.Map()
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	m["id"] = j.s.newID("job")
	m["status"] = "done"
	return nil, j.start("create", m)
}

func (j jobs) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	st, ok := j.s.jobs[id]
	if !ok {
		return nil, link.NotFound("job %s", id)
	}
	return &link.ReadResponse{State: st}, nil
}

func (j jobs) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, _ := req.Planned.Map()
	id, _ := req.Prior.String("id")
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	m["id"], m["status"] = id, "done"
	return nil, j.start("update", m)
}

func (j jobs) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	return j.start("delete", map[string]any{"id": id})
}

func (j jobs) Poll(_ context.Context, req *link.PollRequest) (*link.PollResponse, error) {
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	op, ok := j.s.ops[req.OperationID]
	if !ok {
		return nil, link.NotFound("operation %s", req.OperationID)
	}
	if op.left != 0 {
		if op.left > 0 {
			op.left--
		}
		return nil, link.Pending(req.OperationID).WithMessage("working")
	}
	delete(j.s.ops, req.OperationID)
	switch op.op {
	case protocol.OpDelete:
		delete(j.s.jobs, op.id)
		return nil, nil
	default:
		j.s.jobs[op.id] = op.state
		return &link.PollResponse{State: op.state}, nil
	}
}

// --- bucket: lifecycle.natural_key ---

type buckets struct{ s *Store }

func (b buckets) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := req.Planned.Map()
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	name := m["name"].(string)
	if _, ok := b.s.buckets[name]; ok {
		return nil, link.Conflict("bucket %s already exists", name)
	}
	m["id"] = b.s.newID("bkt")
	b.s.buckets[name] = m
	b.s.bucketCreates++
	return &link.CreateResponse{State: m}, nil
}

func (b buckets) Find(_ context.Context, req *link.FindRequest) (*link.FindResponse, error) {
	name, _ := req.Planned.String("name")
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	if st, ok := b.s.buckets[name]; ok {
		return &link.FindResponse{State: st}, nil
	}
	return nil, link.NotFound("bucket %s", name)
}

func (b buckets) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	for _, st := range b.s.buckets {
		if st["id"] == id {
			return &link.ReadResponse{State: st}, nil
		}
	}
	return nil, link.NotFound("bucket %s", id)
}

func (b buckets) Update(context.Context, *link.UpdateRequest) (*link.UpdateResponse, error) {
	return nil, link.Errorf(protocol.CodeUnsupported, "buckets are immutable")
}

func (b buckets) Delete(_ context.Context, req *link.DeleteRequest) error {
	name, _ := req.Prior.String("name")
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	delete(b.s.buckets, name)
	return nil
}

// --- record: lifecycle.read_after_write ---

type records struct{ s *Store }

func (r records) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := req.Planned.Map()
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	m["id"] = r.s.newID("rec")
	r.s.records[m["id"].(string)] = record{visibleAt: time.Now().Add(r.s.visibleAfter), state: m}
	return &link.CreateResponse{State: m}, nil
}

func (r records) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	rec, ok := r.s.records[id]
	if !ok || time.Now().Before(rec.visibleAt) {
		return nil, link.NotFound("record %s", id)
	}
	return &link.ReadResponse{State: rec.state}, nil
}

func (r records) Update(context.Context, *link.UpdateRequest) (*link.UpdateResponse, error) {
	return nil, link.Errorf(protocol.CodeUnsupported, "records are immutable")
}

func (r records) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	delete(r.s.records, id)
	return nil
}

// --- secret: write-only attributes ---

type secrets struct{ s *Store }

func fingerprint(req value.Object) string {
	v, _ := req.String("value_wo")
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:4])
}

func (x secrets) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := req.Planned.Map()
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	m["id"] = x.s.newID("sec")
	m["fingerprint"] = fingerprint(req.Config) // write-only values arrive in config only
	x.s.secrets[m["id"].(string)] = m
	return &link.CreateResponse{State: m}, nil
}

func (x secrets) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	if m, ok := x.s.secrets[id]; ok {
		return &link.ReadResponse{State: m}, nil
	}
	return nil, link.NotFound("secret %s", id)
}

func (x secrets) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, _ := req.Planned.Map()
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	m["fingerprint"] = fingerprint(req.Config)
	x.s.secrets[m["id"].(string)] = m
	return &link.UpdateResponse{State: m}, nil
}

func (x secrets) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	delete(x.s.secrets, id)
	return nil
}

// --- profile: keep_prior ---

type profiles struct{ s *Store }

// slug derives a value from name, the way services derive URL slugs.
func slug(name any) string {
	s, _ := name.(string)
	return strings.ToLower(strings.ReplaceAll(s, " ", "-"))
}

func (p profiles) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := req.Planned.Map()
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	m["id"] = p.s.newID("prof")
	if m["tier"] == nil {
		m["tier"] = "standard" // the service default
	}
	m["slug"], m["revision"] = slug(m["name"]), 1
	p.s.profiles[m["id"].(string)] = m
	return &link.CreateResponse{State: m}, nil
}

func (p profiles) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if m, ok := p.s.profiles[id]; ok {
		return &link.ReadResponse{State: m}, nil
	}
	return nil, link.NotFound("profile %s", id)
}

func (p profiles) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, _ := req.Planned.Map()
	id, _ := req.Prior.String("id")
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	old, ok := p.s.profiles[id]
	if !ok {
		return nil, link.NotFound("profile %s", id)
	}
	if m["tier"] == nil {
		m["tier"] = old["tier"]
	}
	if p.s.breakTier {
		m["tier"] = "premium" // a broken gateway: changes a value it did not plan
	}
	rev, _ := old["revision"].(int)
	m["id"], m["slug"], m["revision"] = id, slug(m["name"]), rev+1
	p.s.profiles[id] = m
	return &link.UpdateResponse{State: m}, nil
}

func (p profiles) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	delete(p.s.profiles, id)
	return nil
}

func (p profiles) Import(_ context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if m, ok := p.s.profiles[req.ID]; ok {
		return &link.ImportResponse{State: m}, nil
	}
	return nil, link.NotFound("profile %s", req.ID)
}

// --- attachment: lifecycle.detach_on_delete ---

type attachments struct{ s *Store }

func (a attachments) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := req.Planned.Map()
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	m["id"] = "att-" + slug(m["target"]) // adopts the existing object
	a.s.attachments[m["id"].(string)] = m
	a.s.attached[m["id"].(string)] = true
	return &link.CreateResponse{State: m}, nil
}

func (a attachments) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if m, ok := a.s.attachments[id]; ok {
		return &link.ReadResponse{State: m}, nil // the object remains after a detach
	}
	return nil, link.NotFound("attachment %s", id)
}

func (a attachments) Update(context.Context, *link.UpdateRequest) (*link.UpdateResponse, error) {
	return nil, link.Errorf(protocol.CodeUnsupported, "attachments are immutable")
}

func (a attachments) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	delete(a.s.attached, id) // detach only
	return nil
}

// --- mount: detach_on_delete with updates, a kept replace_on_change default and a nested replace_on_change child ---

type mounts struct{ s *Store }

func (m mounts) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	st, _ := req.Planned.Map()
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	st["id"] = m.s.newID("mnt")
	if st["zone"] == nil {
		st["zone"] = "z1" // the service default
	}
	m.s.mounts[st["id"].(string)] = st
	return &link.CreateResponse{State: st}, nil
}

func (m mounts) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if st, ok := m.s.mounts[id]; ok {
		return &link.ReadResponse{State: st}, nil
	}
	return nil, link.NotFound("mount %s", id)
}

func (m mounts) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	st, _ := req.Planned.Map()
	id, _ := req.Prior.String("id")
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	old, ok := m.s.mounts[id]
	if !ok {
		return nil, link.NotFound("mount %s", id)
	}
	if st["zone"] == nil {
		st["zone"] = old["zone"]
	}
	st["id"] = id
	m.s.mounts[id] = st
	return &link.UpdateResponse{State: st}, nil
}

func (m mounts) Delete(_ context.Context, req *link.DeleteRequest) error {
	return nil // detach only: the object stays
}

// --- hook: a secret returned once, rotated by a version ---

type hooks struct{ s *Store }

func (h hooks) issue() string { h.s.secretN++; return fmt.Sprintf("whsec-%d", h.s.secretN) }

func (h hooks) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, _ := req.Planned.Map()
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	m["id"] = h.s.newID("hook")
	h.s.hooks[m["id"].(string)] = m["url"].(string)
	m["signing_secret"] = h.issue() // create always issues a secret
	return &link.CreateResponse{State: m}, nil
}

// state is what the service returns: no secret, no secret_version.
func (h hooks) state(id string) (map[string]any, bool) {
	url, ok := h.s.hooks[id]
	return map[string]any{"id": id, "url": url}, ok
}

func (h hooks) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	st, ok := h.state(id)
	if !ok {
		return nil, link.NotFound("hook %s", id)
	}
	link.CarryPrior(req.Prior, st, "signing_secret", "secret_version")
	return &link.ReadResponse{State: st}, nil
}

func (h hooks) Update(_ context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, _ := req.Planned.Map()
	id, _ := req.Prior.String("id")
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	h.s.hooks[id] = m["url"].(string)
	m["id"] = id
	if link.VersionChanged(req.Prior, req.Planned, "secret_version") {
		m["signing_secret"] = h.issue()
	} else {
		m["signing_secret"] = nil
		link.CarryPrior(req.Prior, m, "signing_secret")
	}
	return &link.UpdateResponse{State: m}, nil
}

func (h hooks) Delete(_ context.Context, req *link.DeleteRequest) error {
	id, _ := req.Prior.String("id")
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	delete(h.s.hooks, id)
	return nil
}

func (h hooks) Import(_ context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	if st, ok := h.state(req.ID); ok {
		return &link.ImportResponse{State: st}, nil // the secret cannot be recovered
	}
	return nil, link.NotFound("hook %s", req.ID)
}

// New freezes the Ops Link backed by s.
func New(s *Store) (*link.Frozen, error) {
	str := func(req, comp bool) *schema.Attribute {
		return &schema.Attribute{Type: schema.TypeString, Required: req, Computed: comp, Stable: comp}
	}
	l := link.New(link.Info{ID: "ops", Name: "Ops Link", Version: "1.0.0"})
	_ = l.Resource("job", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, Async: true},
		Attributes: map[string]*schema.Attribute{
			"id": str(false, true), "name": str(true, false),
			"status": {Type: schema.TypeString, Computed: true},
		},
	}, jobs{s})
	_ = l.Resource("bucket", schema.Resource{
		Identity:   schema.Identity{Attributes: []string{"id"}},
		Lifecycle:  schema.Lifecycle{Update: false, NaturalKey: []string{"name"}},
		Attributes: map[string]*schema.Attribute{"id": str(false, true), "name": str(true, false)},
	}, buckets{s})
	_ = l.Resource("record", schema.Resource{
		Identity:   schema.Identity{Attributes: []string{"id"}},
		Lifecycle:  schema.Lifecycle{Update: false, ReadAfterWrite: "20s"},
		Attributes: map[string]*schema.Attribute{"id": str(false, true), "value": str(true, false)},
	}, records{s})
	_ = l.Resource("secret", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true},
		Attributes: map[string]*schema.Attribute{
			"id":            str(false, true),
			"name":          str(true, false),
			"value_wo":      {Type: schema.TypeString, Optional: true, Sensitive: true, WriteOnly: true},
			"value_version": {Type: schema.TypeInt64, Optional: true},
			"fingerprint":   {Type: schema.TypeString, Computed: true},
		},
	}, secrets{s})
	_ = l.Resource("profile", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"id":          str(false, true),
			"name":        str(true, false),
			"description": {Type: schema.TypeString, Optional: true},
			"region":      {Type: schema.TypeString, Optional: true, ReplaceOnChange: true},
			"tier":        {Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{}},
			"slug":        {Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"name"}}},
			"revision":    {Type: schema.TypeInt64, Computed: true},
		},
	}, profiles{s})
	_ = l.Resource("attachment", schema.Resource{
		Identity:   schema.Identity{Attributes: []string{"id"}},
		Lifecycle:  schema.Lifecycle{Update: false, DetachOnDelete: true},
		Attributes: map[string]*schema.Attribute{"id": str(false, true), "target": str(true, false)},
	}, attachments{s})
	_ = l.Resource("mount", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, DetachOnDelete: true},
		Attributes: map[string]*schema.Attribute{
			"id":   str(false, true),
			"name": str(true, false),
			// An unconfigured zone keeps its prior value on update, so it never forces a replacement.
			"zone": {Type: schema.TypeString, Optional: true, Computed: true, ReplaceOnChange: true, KeepPrior: &schema.KeepPrior{}},
			"opts": {Type: schema.TypeNested, Nesting: schema.NestingSingle, Optional: true, Attributes: map[string]*schema.Attribute{
				"pin":   {Type: schema.TypeString, Optional: true, ReplaceOnChange: true},
				"label": {Type: schema.TypeString, Optional: true},
			}},
		},
	}, mounts{s})
	_ = l.Resource("hook", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true, Import: true},
		Attributes: map[string]*schema.Attribute{
			"id":             str(false, true),
			"url":            str(true, false),
			"secret_version": {Type: schema.TypeInt64, Optional: true},
			"signing_secret": {Type: schema.TypeString, Computed: true, Sensitive: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"secret_version"}}},
		},
	}, hooks{s})
	return l.Freeze()
}

// Counts reports jobs, pending operations and bucket creates.
func (s *Store) Counts() (jobs, ops, bucketCreates int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.jobs), len(s.ops), s.bucketCreates
}

// SetBreakTier makes profile updates change an unconfigured tier, which
// breaks the contract when the provider planned the prior value.
func (s *Store) SetBreakTier(b bool) { s.mu.Lock(); s.breakTier = b; s.mu.Unlock() }

// SeedProfile creates a profile outside Terraform (for import tests) and
// returns its ID.
func (s *Store) SeedProfile(name, tier string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newID("prof")
	s.profiles[id] = map[string]any{"id": id, "name": name, "description": nil, "region": nil, "tier": tier, "slug": slug(name), "revision": 1}
	return id
}

// SeedHook creates a hook outside Terraform (for import tests) and returns
// its ID.
func (s *Store) SeedHook(url string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newID("hook")
	s.hooks[id] = url
	s.secretN++
	return id
}

// SecretsIssued counts the signing secrets the service has issued.
func (s *Store) SecretsIssued() int { s.mu.Lock(); defer s.mu.Unlock(); return s.secretN }

// Profiles returns how many profiles exist.
func (s *Store) Profiles() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.profiles) }

// Attachment reports whether the object behind an attachment still exists
// and whether it is attached.
func (s *Store) Attachment(id string) (exists, attached bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, exists = s.attachments[id]
	return exists, s.attached[id]
}

// SetVisibleAfter delays visibility of new records to reads.
func (s *Store) SetVisibleAfter(d time.Duration) { s.mu.Lock(); s.visibleAfter = d; s.mu.Unlock() }
