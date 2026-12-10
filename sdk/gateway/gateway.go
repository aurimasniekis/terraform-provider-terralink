// Package gateway serves frozen Links over the Terralink runtime protocol.
//
// Gateway is framework-neutral. It implements http.Handler, which plugs
// directly into net/http, chi, gorilla/mux, gin (gin.WrapH), echo
// (echo.WrapHandler) and anything else that accepts an http.Handler; and it
// exposes Dispatch for transports that are not net/http based (fasthttp,
// fiber, serverless runtimes).
//
// The gateway performs no authentication or authorization: wrap it in the
// service's own middleware. Handlers receive the request context, so
// identities established by middleware are available to them, and
// RequestFromContext returns the original *http.Request.
package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/observe"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

// DefaultMaxBodyBytes bounds request bodies.
const DefaultMaxBodyBytes = 16 << 20

// Gateway routes protocol requests to frozen Links. It is immutable after
// New and safe for concurrent use.
type Gateway struct {
	links         map[string][]*link.Frozen // by link id, in registration order
	schemas       bool
	prefix        string
	maxBody       int64
	logger        *slog.Logger
	observer      observe.Observer
	discoveryJSON []byte
}

// Option configures a Gateway.
type Option func(*Gateway)

// WithSchemaEndpoints enables or disables serving schema documents
// (GET .../schema and .../schemas/{digest}). Enabled by default.
func WithSchemaEndpoints(enabled bool) Option { return func(g *Gateway) { g.schemas = enabled } }

// WithPathPrefix strips a mount prefix (for example "/api") from request
// paths before routing. Equivalent to http.StripPrefix.
func WithPathPrefix(prefix string) Option {
	return func(g *Gateway) { g.prefix = strings.TrimSuffix(prefix, "/") }
}

// WithMaxBodyBytes bounds request body size (default 16 MiB).
func WithMaxBodyBytes(n int64) Option { return func(g *Gateway) { g.maxBody = n } }

// WithLogger sets a structured logger. The default discards logs.
func WithLogger(l *slog.Logger) Option { return func(g *Gateway) { g.logger = l } }

// WithObserver sets a metrics/tracing hook.
func WithObserver(o observe.Observer) Option { return func(g *Gateway) { g.observer = o } }

// New builds a gateway serving the given frozen Links. Several versions of
// the same Link may be served side by side during a migration window; each
// request is routed by the contract digest it names.
func New(links []*link.Frozen, opts ...Option) (*Gateway, error) {
	g := &Gateway{
		links:    map[string][]*link.Frozen{},
		schemas:  true,
		maxBody:  DefaultMaxBodyBytes,
		logger:   slog.New(slog.DiscardHandler),
		observer: observe.Nop{},
	}
	for _, o := range opts {
		o(g)
	}
	if len(links) == 0 {
		return nil, errors.New("gateway: at least one frozen Link is required")
	}
	for _, f := range links {
		if f == nil {
			return nil, errors.New("gateway: nil Link")
		}
		for _, other := range g.links[f.ID()] {
			if other.Digest() == f.Digest() {
				return nil, fmt.Errorf("gateway: Link %q contract %s registered twice", f.ID(), f.Digest())
			}
			if other.Version() == f.Version() {
				return nil, fmt.Errorf("gateway: Link %q version %s registered twice with different contracts", f.ID(), f.Version())
			}
		}
		g.links[f.ID()] = append(g.links[f.ID()], f)
	}
	d := protocol.Discovery{Protocols: []string{protocol.Version}, Links: map[string]protocol.DiscoveryLink{}}
	for id, versions := range g.links {
		dl := protocol.DiscoveryLink{Name: versions[len(versions)-1].Name()}
		for _, f := range versions {
			dl.Contracts = append(dl.Contracts, protocol.DiscoveryVersion{Version: f.Version(), Digest: f.Digest()})
		}
		d.Links[id] = dl
	}
	g.discoveryJSON, _ = json.Marshal(d)
	return g, nil
}

// MustNew is New that panics on error.
func MustNew(links []*link.Frozen, opts ...Option) *Gateway {
	g, err := New(links, opts...)
	if err != nil {
		panic(err)
	}
	return g
}

// Request is a transport-neutral HTTP request.
type Request struct {
	Method string
	// Path is the URL path (without query string).
	Path   string
	Header http.Header
	Body   []byte
}

// Response is a transport-neutral HTTP response.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

type ctxKey struct{}

// MaxBodyBytes is the request body limit; adapters that read bodies
// themselves enforce it.
func (g *Gateway) MaxBodyBytes() int64 { return g.maxBody }

// WithHTTPRequest returns ctx carrying r, so handlers can use
// RequestFromContext. Adapters for non-net/http servers can call it with a
// request they build.
func WithHTTPRequest(ctx context.Context, r *http.Request) context.Context {
	return context.WithValue(ctx, ctxKey{}, r)
}

// RequestFromContext returns the *http.Request when the gateway is served
// through ServeHTTP.
func RequestFromContext(ctx context.Context) (*http.Request, bool) {
	r, ok := ctx.Value(ctxKey{}).(*http.Request)
	return r, ok
}

// ServeHTTP implements http.Handler.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, g.maxBody))
	if err != nil {
		writeResponse(w, errorResponse(http.StatusRequestEntityTooLarge, protocol.CodeInvalidArgument, "Request body too large or unreadable", err.Error(), 0))
		return
	}
	ctx := context.WithValue(r.Context(), ctxKey{}, r)
	resp := g.Dispatch(ctx, Request{Method: r.Method, Path: r.URL.Path, Header: r.Header, Body: body})
	writeResponse(w, resp)
}

func writeResponse(w http.ResponseWriter, resp Response) {
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body)
}

// Dispatch handles one request. It never panics on malformed input; handler
// panics are recovered and reported as internal errors.
func (g *Gateway) Dispatch(ctx context.Context, req Request) (resp Response) {
	start := time.Now()
	ev := observe.Event{Method: req.Method, Path: req.Path}
	reqID := ""
	if req.Header != nil {
		reqID = req.Header.Get(protocol.HeaderRequestID)
	}
	if reqID == "" {
		reqID = newRequestID()
	}
	ev.RequestID = reqID
	defer func() {
		if p := recover(); p != nil {
			g.logger.ErrorContext(ctx, "terralink handler panic", "request_id", reqID, "panic", fmt.Sprint(p))
			resp = errorResponse(http.StatusInternalServerError, protocol.CodeInternal, "Internal error in Link gateway", "The gateway recovered from a panic; quote the request ID when reporting it.", 0)
		}
		if resp.Header == nil {
			resp.Header = http.Header{}
		}
		resp.Header.Set(protocol.HeaderRequestID, reqID)
		ev.Status = resp.Status
		if ev.Code == "" && resp.Status >= 400 {
			var er protocol.ErrorResponse
			if json.Unmarshal(resp.Body, &er) == nil && len(er.Diagnostics) > 0 {
				ev.Code = er.Diagnostics[0].Code
			}
		}
		ev.Duration = time.Since(start)
		g.observer.Observe(ctx, ev)
		g.logger.InfoContext(ctx, "terralink request", "request_id", reqID, "method", req.Method, "path", req.Path,
			"link", ev.Link, "type", ev.Type, "op", ev.Op, "status", resp.Status, "code", ev.Code, "duration", ev.Duration)
	}()

	if int64(len(req.Body)) > g.maxBody {
		return errorResponse(http.StatusRequestEntityTooLarge, protocol.CodeInvalidArgument, "Request body too large", fmt.Sprintf("The limit is %d bytes.", g.maxBody), 0)
	}
	p := req.Path
	if g.prefix != "" {
		if !strings.HasPrefix(p, g.prefix+"/") {
			return notFound("no route for " + p)
		}
		p = strings.TrimPrefix(p, g.prefix)
	}

	if p == protocol.WellKnownPath {
		if req.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet)
		}
		return jsonResponse(http.StatusOK, g.discoveryJSON)
	}
	rest, ok := strings.CutPrefix(p, protocol.BasePath+"/links/")
	if !ok {
		return notFound("no route for " + p)
	}
	parts := strings.Split(rest, "/")
	linkID := parts[0]
	ev.Link = linkID
	versions, ok := g.links[linkID]
	if !ok {
		return errorResponse(http.StatusNotFound, protocol.CodeUnsupported, fmt.Sprintf("Link %q is not served by this gateway", linkID), "", 0)
	}

	switch {
	case len(parts) == 2 && parts[1] == "schema":
		if !g.schemas {
			return notFound("schema endpoints are disabled")
		}
		if req.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet)
		}
		return schemaResponse(versions[len(versions)-1])
	case len(parts) == 3 && parts[1] == "schemas":
		if !g.schemas {
			return notFound("schema endpoints are disabled")
		}
		if req.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet)
		}
		for _, f := range versions {
			if f.Digest() == parts[2] {
				return schemaResponse(f)
			}
		}
		return errorResponse(http.StatusNotFound, protocol.CodeNotFound, "No schema with digest "+parts[2], "", 0)
	case len(parts) == 2 && parts[1] == "handshake":
		ev.Op = "handshake"
		if req.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost)
		}
		var hr protocol.HandshakeRequest
		if err := decode(req.Body, &hr); err != nil {
			return badRequest(err)
		}
		f, errResp := selectContract(versions, hr.Protocol, hr.Contract)
		if errResp != nil {
			ev.Code = protocol.CodeIncompatibleContract
			return *errResp
		}
		b, _ := json.Marshal(protocol.HandshakeResponse{Protocol: protocol.Version, Contract: f.Contract()})
		return jsonResponse(http.StatusOK, b)
	case len(parts) == 4 && parts[1] == "resources" && resourceOps[parts[3]]:
		ev.Type, ev.Op = parts[2], parts[3]
		if req.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost)
		}
		var rr protocol.ResourceRequest
		if err := decode(req.Body, &rr); err != nil {
			return badRequest(err)
		}
		if rr.RequestID == "" {
			rr.RequestID = reqID
		}
		f, errResp := selectContract(versions, rr.Protocol, rr.Contract)
		if errResp != nil {
			ev.Code = protocol.CodeIncompatibleContract
			return *errResp
		}
		ctx, cancel := withDeadline(ctx, rr.Deadline)
		defer cancel()
		out, err := f.ServeResource(ctx, parts[2], parts[3], &rr)
		if err != nil {
			return g.failure(ctx, &ev, reqID, err)
		}
		b, _ := json.Marshal(out)
		if out.Operation != nil {
			return jsonResponse(http.StatusAccepted, b)
		}
		return jsonResponse(http.StatusOK, b)
	case len(parts) == 4 && parts[1] == "data-sources" && parts[3] == "read":
		ev.Type, ev.Op = parts[2], "read"
		if req.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost)
		}
		var dr protocol.DataSourceRequest
		if err := decode(req.Body, &dr); err != nil {
			return badRequest(err)
		}
		if dr.RequestID == "" {
			dr.RequestID = reqID
		}
		f, errResp := selectContract(versions, dr.Protocol, dr.Contract)
		if errResp != nil {
			ev.Code = protocol.CodeIncompatibleContract
			return *errResp
		}
		ctx, cancel := withDeadline(ctx, dr.Deadline)
		defer cancel()
		out, err := f.ServeDataSource(ctx, parts[2], &dr)
		if err != nil {
			return g.failure(ctx, &ev, reqID, err)
		}
		b, _ := json.Marshal(out)
		return jsonResponse(http.StatusOK, b)
	}
	return notFound("no route for " + p)
}

func (g *Gateway) failure(ctx context.Context, ev *observe.Event, reqID string, err error) Response {
	diag, e := link.AsProtocolError(err)
	ev.Code = e.Code
	if e.Code == protocol.CodeInternal {
		g.logger.ErrorContext(ctx, "terralink handler error", "request_id", reqID, "link", ev.Link, "type", ev.Type, "op", ev.Op, "error", err.Error())
	}
	body, _ := json.Marshal(protocol.ErrorResponse{Diagnostics: []protocol.Diagnostic{diag}, RetryAfter: int(e.RetryAfter / time.Second)})
	resp := jsonResponse(protocol.StatusForCode(e.Code), body)
	if e.RetryAfter > 0 {
		resp.Header.Set("Retry-After", strconv.Itoa(int(e.RetryAfter/time.Second)))
	}
	return resp
}

func selectContract(versions []*link.Frozen, proto string, c protocol.Contract) (*link.Frozen, *Response) {
	if proto != protocol.Version {
		r := errorResponse(http.StatusConflict, protocol.CodeIncompatibleContract,
			fmt.Sprintf("Unsupported protocol version %q", proto), "This gateway speaks protocol version "+protocol.Version+".", 0)
		return nil, &r
	}
	if c.Link != versions[0].ID() {
		r := errorResponse(http.StatusConflict, protocol.CodeIncompatibleContract,
			fmt.Sprintf("Contract is for Link %q, but this endpoint serves Link %q", c.Link, versions[0].ID()),
			"The contract's link must match the Link in the request path.", 0)
		return nil, &r
	}
	for _, f := range versions {
		if f.Digest() == c.Digest {
			return f, nil
		}
	}
	served := make([]string, 0, len(versions))
	for _, f := range versions {
		served = append(served, f.Version()+" ("+f.Digest()+")")
	}
	sort.Strings(served)
	r := errorResponse(http.StatusConflict, protocol.CodeIncompatibleContract,
		fmt.Sprintf("Link %q contract %s (version %s) is not served by this gateway", versions[0].ID(), c.Digest, c.Version),
		"Served contracts: "+strings.Join(served, ", ")+". Update the Link schema pinned in terralink.hcl / .terralink.cache, or ask the Link owner to keep serving the pinned contract.", 0)
	return nil, &r
}

func schemaResponse(f *link.Frozen) Response {
	r := jsonResponse(http.StatusOK, f.Pretty())
	r.Header.Set(protocol.HeaderContract, f.Digest())
	r.Header.Set("ETag", strconv.Quote(f.Digest()))
	return r
}

func withDeadline(ctx context.Context, deadline string) (context.Context, context.CancelFunc) {
	if deadline == "" {
		return context.WithCancel(ctx)
	}
	t, err := time.Parse(time.RFC3339Nano, deadline)
	if err != nil {
		return context.WithCancel(ctx)
	}
	return context.WithDeadline(ctx, t)
}

// decode reads a request body strictly: one JSON value, no trailing data, and
// only the protocol's field names, matched exactly. (encoding/json matches
// field names case-insensitively, so DisallowUnknownFields alone would accept
// "PROTOCOL" for "protocol".)
func decode(body []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after the JSON body")
	}
	return exactFields(body, reflect.TypeOf(dst))
}

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

// exactFields reports the first object key in data that is not, byte for
// byte, the JSON name of a field of t. Values of type json.RawMessage (user
// data such as config and state) are not inspected.
func exactFields(data []byte, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == rawMessageType {
		return nil
	}
	switch t.Kind() {
	case reflect.Struct:
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
			return nil // null, or already rejected by the typed decode
		}
		fields := map[string]reflect.Type{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" || !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			fields[name] = f.Type
		}
		for k, v := range obj {
			ft, ok := fields[k]
			if !ok {
				return fmt.Errorf("json: unknown field %q", k)
			}
			if err := exactFields(v, ft); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return nil
		}
		for _, it := range items {
			if err := exactFields(it, t.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}

func jsonResponse(status int, body []byte) Response {
	h := http.Header{}
	h.Set("Content-Type", protocol.ContentType)
	h.Set("Cache-Control", "no-store")
	return Response{Status: status, Header: h, Body: body}
}

func errorResponse(status int, code, summary, detail string, retryAfter int) Response {
	b, _ := json.Marshal(protocol.ErrorResponse{
		Diagnostics: []protocol.Diagnostic{{Severity: protocol.SeverityError, Code: code, Summary: summary, Detail: detail}},
		RetryAfter:  retryAfter,
	})
	return jsonResponse(status, b)
}

func badRequest(err error) Response {
	return errorResponse(http.StatusBadRequest, protocol.CodeInvalidArgument, "Malformed protocol request", err.Error(), 0)
}

// resourceOps are the resource operations of protocol v1.
var resourceOps = map[string]bool{
	protocol.OpCreate: true, protocol.OpRead: true, protocol.OpUpdate: true, protocol.OpDelete: true,
	protocol.OpImport: true, protocol.OpPoll: true, protocol.OpLookup: true,
}

func notFound(detail string) Response {
	return errorResponse(http.StatusNotFound, protocol.CodeUnsupported, "Not a Terralink route", detail, 0)
}

func methodNotAllowed(allow string) Response {
	r := errorResponse(http.StatusMethodNotAllowed, protocol.CodeUnsupported, "Method not allowed", "Use "+allow+".", 0)
	r.Header.Set("Allow", allow)
	return r
}

func newRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
