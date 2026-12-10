package link

import (
	"context"
	"encoding/json"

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
