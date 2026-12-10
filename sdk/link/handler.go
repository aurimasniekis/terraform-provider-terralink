package link

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

// ResourceHandler implements the lifecycle of one resource type.
//
// Handlers are called concurrently and must be safe for concurrent use.
// The context carries the caller's deadline and is cancelled when the
// provider gives up; with the net/http gateway it is the HTTP request's
// context, so authentication middleware results are available on it.
//
// Consistency rules (enforced by the SDK and again by the provider):
//   - Create/Update must return every configured (non-computed) attribute
//     exactly as planned. Normalizing user input is not allowed; reject it
//     with InvalidArgument instead.
//   - Values listed as unknown in the plan (computed attributes) must be
//     decided and returned.
//   - Read returns the current remote state, or NotFound if the instance
//     is gone; Terraform then plans to re-create it.
type ResourceHandler interface {
	Create(ctx context.Context, req *CreateRequest) (*CreateResponse, error)
	Read(ctx context.Context, req *ReadRequest) (*ReadResponse, error)
	Update(ctx context.Context, req *UpdateRequest) (*UpdateResponse, error)
	Delete(ctx context.Context, req *DeleteRequest) error
}

// Importer is implemented by resource handlers whose schema declares
// lifecycle.import. Import resolves a user-supplied ID into full state.
type Importer interface {
	Import(ctx context.Context, req *ImportRequest) (*ImportResponse, error)
}

// DataSourceHandler implements a data source lookup.
type DataSourceHandler interface {
	Read(ctx context.Context, req *DataSourceReadRequest) (*DataSourceReadResponse, error)
}

// RequestInfo is common to every request.
type RequestInfo struct {
	// Contract is the frozen contract the provider is using.
	Contract protocol.Contract
	// RequestID correlates provider and gateway logs.
	RequestID string
}

// CreateRequest asks the handler to create an instance.
type CreateRequest struct {
	RequestInfo
	// IdempotencyKey is set when the resource declares idempotent_create;
	// a retried create carries the same key and must not create a duplicate.
	IdempotencyKey string
	Config         value.Object
	Planned        value.Object
}

// CreateResponse returns the created instance's state.
type CreateResponse struct {
	// State is a value.Object or any JSON-marshalable value (usually a struct
	// with json tags) holding every attribute.
	State any
	// Private is optional opaque data stored in Terraform private state and
	// passed back on later requests for this instance.
	Private any
}

// ReadRequest asks for the current state of an instance.
type ReadRequest struct {
	RequestInfo
	Prior   value.Object
	Private json.RawMessage
}

// ReadResponse returns the observed state.
type ReadResponse struct {
	State   any
	Private any
}

// UpdateRequest asks the handler to update an instance in place.
type UpdateRequest struct {
	RequestInfo
	Config  value.Object
	Planned value.Object
	Prior   value.Object
	Private json.RawMessage
}

// UpdateResponse returns the updated state.
type UpdateResponse struct {
	State   any
	Private any
}

// DeleteRequest asks the handler to delete an instance. Deleting an
// instance that no longer exists must succeed (or return NotFound, which
// the provider treats as success).
type DeleteRequest struct {
	RequestInfo
	Prior   value.Object
	Private json.RawMessage
}

// ImportRequest asks the handler to resolve an import ID.
type ImportRequest struct {
	RequestInfo
	ID string
}

// ImportResponse returns the full state of the imported instance.
type ImportResponse struct {
	State   any
	Private any
}

// DataSourceReadRequest carries the data source configuration.
type DataSourceReadRequest struct {
	RequestInfo
	Config value.Object
}

// DataSourceReadResponse returns every attribute of the data source.
type DataSourceReadResponse struct {
	State any
}

// PendingError reports, from Create, Update, Delete or Poll, that an
// operation was accepted but has not finished. It is only valid for
// resources that declare lifecycle.async and implement Poller. The
// provider polls until Poll returns a result or an error.
type PendingError struct {
	// ID identifies the operation; it is passed back to Poll.
	ID string
	// PollAfter suggests the delay before the next poll (default 2s).
	PollAfter time.Duration
	// State is an optional partial state, typically holding the new id,
	// so Terraform can track the instance if the operation outlives the
	// provider's operation timeout. Known planned values are merged in.
	State any
	// Private is optional data stored with the partial state.
	Private any
	// Message is a short progress note shown in logs.
	Message string
}

func (p *PendingError) Error() string {
	return fmt.Sprintf("operation %s still in progress", p.ID)
}

// Pending starts a PendingError for operation id.
func Pending(id string) *PendingError { return &PendingError{ID: id} }

// WithState attaches a partial state.
func (p *PendingError) WithState(state any) *PendingError { c := *p; c.State = state; return &c }

// WithPollAfter sets the suggested polling delay.
func (p *PendingError) WithPollAfter(d time.Duration) *PendingError {
	c := *p
	c.PollAfter = d
	return &c
}

// WithMessage sets a progress note.
func (p *PendingError) WithMessage(format string, args ...any) *PendingError {
	c := *p
	c.Message = fmt.Sprintf(format, args...)
	return &c
}

// Poller is implemented by handlers of lifecycle.async resources.
type Poller interface {
	// Poll returns the final result of an operation, a *PendingError while
	// it is still running, or the error it failed with. For a finished
	// delete the response may be nil.
	Poll(ctx context.Context, req *PollRequest) (*PollResponse, error)
}

// PollRequest identifies the operation being polled. Config, Planned and
// Prior are those of the request that started it.
type PollRequest struct {
	RequestInfo
	// Operation is "create", "update" or "delete".
	Operation   string
	OperationID string
	Config      value.Object
	Planned     value.Object
	Prior       value.Object
	Private     json.RawMessage
}

// PollResponse is the final result of a create or update.
type PollResponse struct {
	State   any
	Private any
}

// Finder is implemented by handlers of resources that declare
// lifecycle.natural_key. After a create whose outcome is unknown, the
// provider calls Find to check whether the instance was created.
type Finder interface {
	// Find returns the instance whose natural-key attributes equal those
	// in req.Planned, or NotFound.
	Find(ctx context.Context, req *FindRequest) (*FindResponse, error)
}

// FindRequest carries the planned values of the create being recovered.
type FindRequest struct {
	RequestInfo
	Config  value.Object
	Planned value.Object
}

// FindResponse returns the full state of the found instance.
type FindResponse struct {
	State   any
	Private any
}
