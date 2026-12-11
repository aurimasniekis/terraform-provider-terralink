// Package protocol defines the TerraLink runtime protocol v1 wire format:
// the JSON envelopes exchanged between the TerraLink Terraform Provider and
// a Link gateway over HTTP.
//
// The protocol is an open specification. Any HTTP service, written in any
// language, can implement it; this package is a Go convenience. The
// normative description lives in docs/reference/protocol.md.
package protocol

import (
	"encoding/json"
	"net/http"
)

// Version is the protocol version implemented by this package.
const Version = "1"

// Paths, relative to the gateway's mount point.
const (
	WellKnownPath = "/.well-known/terralink"
	BasePath      = "/terralink/v1"
)

// HTTP headers used by the protocol.
const (
	HeaderRequestID      = "X-Request-Id"
	HeaderIdempotencyKey = "Idempotency-Key"
	HeaderContract       = "Terralink-Contract"
	HeaderTraceparent    = "Traceparent"
	ContentType          = "application/json"
)

// Resource operations.
const (
	OpCreate = "create"
	OpRead   = "read"
	OpUpdate = "update"
	OpDelete = "delete"
	OpImport = "import"
	// OpPoll checks an asynchronous operation (lifecycle.async).
	OpPoll = "poll"
	// OpLookup finds an instance by its natural key (lifecycle.natural_key)
	// after a create whose outcome is unknown.
	OpLookup = "lookup"
)

// Contract identifies the frozen Link contract a request was made under.
type Contract struct {
	// Link is the Link id, for example "foo".
	Link string `json:"link"`
	// Version is the Link schema version, for example "1.2.0".
	Version string `json:"version"`
	// Digest is the contract digest, "sha256:<hex>".
	Digest string `json:"digest"`
}

// Discovery is the response of GET /.well-known/terralink.
type Discovery struct {
	Protocols []string                 `json:"protocols"`
	Links     map[string]DiscoveryLink `json:"links"`
}

// DiscoveryLink lists the contracts a gateway serves for one Link.
type DiscoveryLink struct {
	Name      string             `json:"name"`
	Contracts []DiscoveryVersion `json:"contracts"`
}

// DiscoveryVersion is one served contract.
type DiscoveryVersion struct {
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// HandshakeRequest is the body of POST {base}/links/{link}/handshake.
type HandshakeRequest struct {
	Protocol string   `json:"protocol"`
	Contract Contract `json:"contract"`
	// Capabilities the provider relies on (informational in v1).
	Capabilities []string `json:"capabilities,omitempty"`
}

// HandshakeResponse confirms the gateway serves the requested contract.
type HandshakeResponse struct {
	Protocol     string   `json:"protocol"`
	Contract     Contract `json:"contract"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// ResourceRequest is the body of POST {base}/links/{link}/resources/{type}/{op}.
//
// Values are JSON objects keyed by attribute name:
//   - null means the attribute is null (unset);
//   - unknown values ("known after apply") are never sent; their locations
//     are listed in UnknownPaths as JSON Pointers (RFC 6901);
//   - "number" attributes are JSON numbers with arbitrary precision;
//   - sets are JSON arrays whose order carries no meaning.
type ResourceRequest struct {
	Protocol string   `json:"protocol"`
	Contract Contract `json:"contract"`
	// RequestID correlates logs across provider and gateway.
	RequestID string `json:"request_id"`
	// IdempotencyKey is set on create when the resource declares
	// lifecycle.idempotent_create; retries reuse the same key.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// Deadline is an RFC 3339 timestamp after which the provider stops waiting.
	Deadline string `json:"deadline,omitempty"`
	// Config is the configuration (create, update; null otherwise).
	Config json.RawMessage `json:"config,omitempty"`
	// Prior is the prior state (read, update, delete).
	Prior json.RawMessage `json:"prior,omitempty"`
	// Planned is the planned new state (create, update).
	Planned json.RawMessage `json:"planned,omitempty"`
	// UnknownPaths lists JSON Pointers into Planned whose values are unknown
	// and must be decided by the gateway (computed attributes).
	UnknownPaths []string `json:"unknown_paths,omitempty"`
	// Private is gateway-defined opaque data returned by an earlier
	// response for this instance and stored by Terraform in private state.
	Private json.RawMessage `json:"private,omitempty"`
	// ImportID is the user-supplied import identifier (import only).
	ImportID string `json:"import_id,omitempty"`
	// OperationID identifies the asynchronous operation being polled (poll).
	OperationID string `json:"operation_id,omitempty"`
	// Operation is the operation that started it: create, update or delete
	// (poll).
	Operation string `json:"operation,omitempty"`
}

// ResourceResponse is the success response for resource operations.
type ResourceResponse struct {
	// State is the new state. For read, a missing instance is reported with
	// the not_found error code instead of an empty state.
	State json.RawMessage `json:"state,omitempty"`
	// Private is opaque gateway data to persist with the instance.
	Private json.RawMessage `json:"private,omitempty"`
	// Operation is set, with HTTP status 202, when the gateway accepted the
	// request but has not finished it (lifecycle.async). State may then hold
	// a partial state (for example the new id); the provider polls with
	// OpPoll until the response has no Operation.
	Operation *Operation `json:"operation,omitempty"`
	// Diagnostics may carry warnings.
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
}

// DataSourceRequest is the body of POST {base}/links/{link}/data-sources/{type}/read.
type DataSourceRequest struct {
	Protocol  string          `json:"protocol"`
	Contract  Contract        `json:"contract"`
	RequestID string          `json:"request_id"`
	Deadline  string          `json:"deadline,omitempty"`
	Config    json.RawMessage `json:"config"`
	// UnknownPaths lists JSON Pointers into Config for unknown inputs. Data
	// sources with unknown inputs are normally deferred by Terraform.
	UnknownPaths []string `json:"unknown_paths,omitempty"`
}

// DataSourceResponse is the success response of a data source read.
type DataSourceResponse struct {
	State       json.RawMessage `json:"state"`
	Diagnostics []Diagnostic    `json:"diagnostics,omitempty"`
}

// Severity of a diagnostic.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Diagnostic is a structured message for the Terraform user.
type Diagnostic struct {
	Severity string `json:"severity"`
	// Code is one of the Code* constants for errors.
	Code    string `json:"code,omitempty"`
	Summary string `json:"summary"`
	Detail  string `json:"detail,omitempty"`
	// Path is a JSON Pointer to the attribute the diagnostic is about.
	Path string `json:"path,omitempty"`
}

// ErrorResponse is the body of every non-2xx response.
type ErrorResponse struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
	// RetryAfter, in seconds, hints when to retry rate_limited / unavailable.
	RetryAfter int `json:"retry_after,omitempty"`
}

// Error codes.
const (
	CodeNotFound             = "not_found"
	CodeConflict             = "conflict"
	CodeInvalidArgument      = "invalid_argument"
	CodeUnauthenticated      = "unauthenticated"
	CodePermissionDenied     = "permission_denied"
	CodeRateLimited          = "rate_limited"
	CodeUnavailable          = "unavailable"
	CodeIncompatibleContract = "incompatible_contract"
	CodeUnsupported          = "unsupported"
	CodeInternal             = "internal"
	// CodeContractViolation reports a gateway response that breaks the
	// Link contract, for example a result that changes a planned value.
	CodeContractViolation = "contract_violation"
)

// StatusForCode maps an error code to its HTTP status.
func StatusForCode(code string) int {
	switch code {
	case CodeNotFound:
		return http.StatusNotFound
	case CodeConflict, CodeIncompatibleContract:
		return http.StatusConflict
	case CodeInvalidArgument:
		return http.StatusBadRequest
	case CodeUnauthenticated:
		return http.StatusUnauthorized
	case CodePermissionDenied:
		return http.StatusForbidden
	case CodeRateLimited:
		return http.StatusTooManyRequests
	case CodeUnavailable:
		return http.StatusServiceUnavailable
	case CodeUnsupported:
		return http.StatusNotImplemented
	case CodeContractViolation:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}

// CodeForStatus infers an error code for responses that carry no
// structured body (for example from a proxy).
func CodeForStatus(status int) string {
	switch status {
	case http.StatusNotFound:
		return CodeNotFound
	case http.StatusConflict, http.StatusPreconditionFailed:
		return CodeConflict
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return CodeInvalidArgument
	case http.StatusUnauthorized:
		return CodeUnauthenticated
	case http.StatusForbidden:
		return CodePermissionDenied
	case http.StatusTooManyRequests:
		return CodeRateLimited
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return CodeUnavailable
	case http.StatusNotImplemented:
		return CodeUnsupported
	default:
		return CodeInternal
	}
}

// Retryable reports whether an error code is safe to retry for idempotent
// operations.
func Retryable(code string) bool {
	return code == CodeRateLimited || code == CodeUnavailable
}

// Operation describes an asynchronous operation in progress.
type Operation struct {
	// ID is opaque to the provider and sent back when polling.
	ID string `json:"id"`
	// PollAfter suggests how many seconds to wait before polling again.
	PollAfter int `json:"poll_after,omitempty"`
	// Message is a short human-readable progress note.
	Message string `json:"message,omitempty"`
}
