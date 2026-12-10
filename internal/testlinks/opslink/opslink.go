// Package opslink is a test-only Link exercising asynchronous operations,
// natural-key recovery and eventual consistency.
package opslink

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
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
	records      map[string]time.Time
	visibleAfter time.Duration
}

type jobOp struct {
	id, op string
	left   int
	state  map[string]any
}

// NewStore returns an empty store; operations finish after two polls.
func NewStore() *Store {
	return &Store{jobs: map[string]map[string]any{}, ops: map[string]*jobOp{}, buckets: map[string]map[string]any{}, records: map[string]time.Time{}, pollsLeft: 2}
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
	name, _ := req.Prior.String("name")
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	if st, ok := b.s.buckets[name]; ok {
		return &link.ReadResponse{State: st}, nil
	}
	return nil, link.NotFound("bucket %s", name)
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
	r.s.records[m["id"].(string)] = time.Now().Add(r.s.visibleAfter)
	return &link.CreateResponse{State: m}, nil
}

func (r records) Read(_ context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := req.Prior.String("id")
	st, _ := req.Prior.Map()
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	at, ok := r.s.records[id]
	if !ok || time.Now().Before(at) {
		return nil, link.NotFound("record %s", id)
	}
	return &link.ReadResponse{State: st}, nil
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
	return l.Freeze()
}

// Counts reports jobs, pending operations and bucket creates.
func (s *Store) Counts() (jobs, ops, bucketCreates int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.jobs), len(s.ops), s.bucketCreates
}

// SetVisibleAfter delays visibility of new records to reads.
func (s *Store) SetVisibleAfter(d time.Duration) { s.mu.Lock(); s.visibleAfter = d; s.mu.Unlock() }
