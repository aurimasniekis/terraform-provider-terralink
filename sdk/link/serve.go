package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

// ServeResource executes one resource operation against the frozen
// contract. It is transport-independent: package gateway uses it for HTTP,
// and custom transports may call it directly.
//
// Handler results are validated before they are returned: unknown
// attributes, wrongly typed values, null required attributes and changes
// to planned (configured) values are reported as internal errors, because
// Terraform would reject them later with a far less useful message.
func (f *Frozen) ServeResource(ctx context.Context, typeID, op string, req *protocol.ResourceRequest) (*protocol.ResourceResponse, error) {
	rt, ok := f.resources[typeID]
	if !ok {
		return nil, Errorf(protocol.CodeUnsupported, "resource type %q is not served by Link %q", typeID, f.ID())
	}
	if err := f.checkContract(req.Protocol, req.Contract); err != nil {
		return nil, err
	}
	if rt.def.Removed != nil && (op == protocol.OpCreate || op == protocol.OpUpdate || op == protocol.OpImport) {
		return nil, Errorf(protocol.CodeUnsupported, "resource type %q was removed: %s", typeID, rt.def.Removed.Message)
	}
	info := RequestInfo{Contract: req.Contract, RequestID: req.RequestID}
	config, err := object(req.Config, nil, "config")
	if err != nil {
		return nil, err
	}
	planned, err := object(req.Planned, req.UnknownPaths, "planned")
	if err != nil {
		return nil, err
	}
	prior, err := object(req.Prior, nil, "prior")
	if err != nil {
		return nil, err
	}
	for _, in := range []struct {
		o    value.Object
		what string
	}{{config, "config"}, {planned, "planned"}, {prior, "prior"}} {
		if err := checkInput(rt.def.Attributes, in.o, in.what); err != nil {
			return nil, err
		}
	}

	var state, private any
	switch op {
	case protocol.OpCreate:
		resp, herr := rt.handler.Create(ctx, &CreateRequest{RequestInfo: info, IdempotencyKey: req.IdempotencyKey, Config: config, Planned: planned})
		if herr != nil {
			return pendingOr(rt, typeID, herr, planned)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeContractViolation, "create handler returned no response")
		}
		state, private = resp.State, resp.Private
	case protocol.OpRead:
		resp, herr := rt.handler.Read(ctx, &ReadRequest{RequestInfo: info, Prior: prior, Private: req.Private})
		if herr != nil {
			return nil, handlerError(herr)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeContractViolation, "read handler returned no response")
		}
		state, private = resp.State, resp.Private
	case protocol.OpUpdate:
		if !rt.def.Lifecycle.Update {
			return nil, Errorf(protocol.CodeUnsupported, "resource type %q does not support in-place update", typeID)
		}
		resp, herr := rt.handler.Update(ctx, &UpdateRequest{RequestInfo: info, Config: config, Planned: planned, Prior: prior, Private: req.Private})
		if herr != nil {
			return pendingOr(rt, typeID, herr, planned)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeContractViolation, "update handler returned no response")
		}
		state, private = resp.State, resp.Private
	case protocol.OpDelete:
		if herr := rt.handler.Delete(ctx, &DeleteRequest{RequestInfo: info, Prior: prior, Private: req.Private}); herr != nil && !IsNotFound(herr) {
			return pendingOr(rt, typeID, herr, value.Object{})
		}
		return &protocol.ResourceResponse{}, nil
	case protocol.OpPoll:
		if rt.poller == nil || !rt.def.Lifecycle.Async {
			return nil, Errorf(protocol.CodeUnsupported, "resource type %q does not use asynchronous operations", typeID)
		}
		switch req.Operation {
		case protocol.OpCreate, protocol.OpUpdate, protocol.OpDelete:
		default:
			return nil, InvalidArgument("", "Invalid poll request", fmt.Sprintf("operation must be create, update or delete, got %q", req.Operation))
		}
		if req.OperationID == "" {
			return nil, InvalidArgument("", "Invalid poll request", "operation_id is required")
		}
		resp, herr := rt.poller.Poll(ctx, &PollRequest{RequestInfo: info, Operation: req.Operation, OperationID: req.OperationID,
			Config: config, Planned: planned, Prior: prior, Private: req.Private})
		if req.Operation == protocol.OpDelete {
			if herr != nil && !IsNotFound(herr) {
				return pendingOr(rt, typeID, herr, value.Object{})
			}
			return &protocol.ResourceResponse{}, nil
		}
		if herr != nil {
			return pendingOr(rt, typeID, herr, planned)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeContractViolation, "poll handler returned no response for a finished %s", req.Operation)
		}
		state, private = resp.State, resp.Private
	case protocol.OpLookup:
		if rt.finder == nil || len(rt.def.Lifecycle.NaturalKey) == 0 {
			return nil, Errorf(protocol.CodeUnsupported, "resource type %q does not declare a natural key", typeID)
		}
		resp, herr := rt.finder.Find(ctx, &FindRequest{RequestInfo: info, Config: config, Planned: planned})
		if herr != nil {
			return nil, handlerError(herr)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeContractViolation, "find handler returned no response")
		}
		state, private = resp.State, resp.Private
	case protocol.OpImport:
		if rt.importer == nil || !rt.def.Lifecycle.Import {
			return nil, Errorf(protocol.CodeUnsupported, "resource type %q does not support import", typeID)
		}
		if strings.TrimSpace(req.ImportID) == "" {
			return nil, InvalidArgument("", "Import ID is empty", "Provide the identifier of the instance to import.")
		}
		resp, herr := rt.importer.Import(ctx, &ImportRequest{RequestInfo: info, ID: req.ImportID})
		if herr != nil {
			return nil, handlerError(herr)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeContractViolation, "import handler returned no response")
		}
		state, private = resp.State, resp.Private
	default:
		return nil, Errorf(protocol.CodeUnsupported, "unknown resource operation %q", op)
	}

	raw, err := encodeState(rt.def.Attributes, state, true)
	if err != nil {
		return nil, Errorf(protocol.CodeContractViolation, "%s handler for %q returned invalid state: %v", op, typeID, err)
	}
	if op == protocol.OpCreate || op == protocol.OpUpdate || op == protocol.OpLookup || op == protocol.OpPoll {
		m, err := checkConsistent(rt.def.Attributes, planned, raw, false)
		if err != nil {
			return nil, Errorf(protocol.CodeContractViolation, "%s handler for %q returned invalid state: %v", op, typeID, err)
		}
		if m != nil {
			return nil, m.violation(fmt.Sprintf("%s handler for %q changed a planned value", op, typeID))
		}
	}
	privRaw, err := encodePrivate(private)
	if err != nil {
		return nil, Errorf(protocol.CodeContractViolation, "%s handler for %q returned invalid private data: %v", op, typeID, err)
	}
	return &protocol.ResourceResponse{State: raw, Private: privRaw}, nil
}

// ServeDataSource executes a data source read against the frozen contract.
func (f *Frozen) ServeDataSource(ctx context.Context, typeID string, req *protocol.DataSourceRequest) (*protocol.DataSourceResponse, error) {
	dt, ok := f.dataSources[typeID]
	if !ok {
		return nil, Errorf(protocol.CodeUnsupported, "data source %q is not served by Link %q", typeID, f.ID())
	}
	if err := f.checkContract(req.Protocol, req.Contract); err != nil {
		return nil, err
	}
	config, err := object(req.Config, req.UnknownPaths, "config")
	if err != nil {
		return nil, err
	}
	if err := checkInput(dt.def.Attributes, config, "config"); err != nil {
		return nil, err
	}
	resp, herr := dt.handler.Read(ctx, &DataSourceReadRequest{RequestInfo: RequestInfo{Contract: req.Contract, RequestID: req.RequestID}, Config: config})
	if herr != nil {
		return nil, handlerError(herr)
	}
	if resp == nil {
		return nil, Errorf(protocol.CodeContractViolation, "data source handler returned no response")
	}
	raw, err := encodeState(dt.def.Attributes, resp.State, false)
	if err != nil {
		return nil, Errorf(protocol.CodeContractViolation, "data source handler for %q returned invalid state: %v", typeID, err)
	}
	m, err := checkConsistent(dt.def.Attributes, config, raw, true)
	if err != nil {
		return nil, Errorf(protocol.CodeContractViolation, "data source handler for %q returned invalid state: %v", typeID, err)
	}
	if m != nil {
		return nil, m.violation(fmt.Sprintf("data source handler for %q changed a configured value", typeID))
	}
	return &protocol.DataSourceResponse{State: raw}, nil
}

func (f *Frozen) checkContract(proto string, c protocol.Contract) error {
	if proto != protocol.Version {
		return Errorf(protocol.CodeIncompatibleContract, "unsupported protocol version %q; this gateway speaks %q", proto, protocol.Version)
	}
	if c.Link != f.ID() || c.Digest != f.Digest() {
		return &Error{
			Code:    protocol.CodeIncompatibleContract,
			Summary: fmt.Sprintf("Link %q contract %s is not served by this gateway", c.Link, c.Digest),
			Detail:  fmt.Sprintf("The gateway serves %s version %s (%s).", f.ID(), f.Version(), f.Digest()),
		}
	}
	return nil
}

func handlerError(err error) error {
	var e *Error
	if errors.As(err, &e) {
		if e.Code == "" {
			cp := *e
			cp.Code = protocol.CodeInternal
			return &cp
		}
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return Errorf(protocol.CodeUnavailable, "operation cancelled or timed out")
	}
	// Plain errors are not exposed to Terraform users; the gateway logs them.
	return &internalError{cause: err}
}

// internalError hides a handler's raw error from the response while keeping
// it available for logging via errors.Unwrap.
type internalError struct{ cause error }

func (e *internalError) Error() string { return "internal: " + e.cause.Error() }
func (e *internalError) Unwrap() error { return e.cause }

// AsProtocolError converts any error returned by ServeResource or
// ServeDataSource into a protocol error code and diagnostic. Messages of
// plain (non-*Error) errors are replaced with a generic summary.
func AsProtocolError(err error) (protocol.Diagnostic, *Error) {
	var e *Error
	if errors.As(err, &e) {
		return protocol.Diagnostic{Severity: protocol.SeverityError, Code: e.Code, Summary: e.Summary, Detail: e.Detail, Path: e.Path}, e
	}
	e = &Error{Code: protocol.CodeInternal, Summary: "Internal error in Link gateway", Detail: "The gateway logged the cause; quote the request ID when reporting it."}
	return protocol.Diagnostic{Severity: protocol.SeverityError, Code: e.Code, Summary: e.Summary, Detail: e.Detail}, e
}

func object(raw json.RawMessage, unknown []string, what string) (value.Object, error) {
	o, err := value.FromJSON(raw, unknown)
	if err != nil {
		return value.Object{}, InvalidArgument("", "Malformed request", what+": "+err.Error())
	}
	return o, nil
}

func encodePrivate(p any) (json.RawMessage, error) {
	if p == nil {
		return nil, nil
	}
	if raw, ok := p.(json.RawMessage); ok {
		if len(raw) == 0 {
			return nil, nil
		}
		if !json.Valid(raw) {
			return nil, errors.New("not valid JSON")
		}
		return raw, nil
	}
	return json.Marshal(p)
}

func decodeGeneric(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// encodeState marshals a handler's state, then checks it against the schema.
func encodeState(attrs map[string]*schema.Attribute, state any, isResource bool) (json.RawMessage, error) {
	var raw []byte
	switch s := state.(type) {
	case nil:
		return nil, errors.New("state is nil")
	case value.Object:
		if s.IsNull() {
			return nil, errors.New("state is null")
		}
		raw = s.JSON()
	case json.RawMessage:
		raw = s
	default:
		b, err := json.Marshal(state)
		if err != nil {
			return nil, err
		}
		raw = b
	}
	v, err := decodeGeneric(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("state must be a JSON object")
	}
	// Write-only values live only in configuration; never return them.
	for name, a := range attrs {
		if a.WriteOnly {
			m[name] = nil
		}
	}
	if err := checkObject(attrs, m, ""); err != nil {
		return nil, err
	}
	// Fill absent attributes with null so every response is complete.
	for name := range attrs {
		if _, ok := m[name]; !ok {
			m[name] = nil
		}
	}
	return json.Marshal(m)
}

func checkObject(attrs map[string]*schema.Attribute, m map[string]any, prefix string) error {
	return checkObjectMode(attrs, m, prefix, true)
}

// checkObjectMode type-checks an object; when strict, required attributes
// must not be null (outputs), otherwise nulls are allowed anywhere (inputs,
// where unknown values travel as null).
func checkObjectMode(attrs map[string]*schema.Attribute, m map[string]any, prefix string, strict bool) error {
	for k := range m {
		if _, ok := attrs[k]; !ok {
			return fmt.Errorf("%s/%s: attribute is not defined in the schema", prefix, k)
		}
	}
	for _, name := range sortedKeys(attrs) {
		a := attrs[name]
		v := m[name]
		p := prefix + "/" + name
		if v == nil {
			if a.Required && strict {
				return fmt.Errorf("%s: required attribute is null", p)
			}
			continue
		}
		if err := checkValueMode(a, a.Spec(), v, p, strict); err != nil {
			return err
		}
	}
	return nil
}

// checkProtocolValue type-checks a wire value. Unlike schema defaults, wire
// numbers are JSON numbers.
func checkProtocolValue(a *schema.Attribute, t *schema.TypeSpec, v any, p string) error {
	return checkValueMode(a, t, v, p, true)
}

func checkValueMode(a *schema.Attribute, t *schema.TypeSpec, v any, p string, strict bool) error {
	if v == nil {
		return nil
	}
	switch t.Type {
	case schema.TypeString:
		if _, ok := v.(string); !ok {
			return fmt.Errorf("%s: expected string, got %T", p, v)
		}
	case schema.TypeBool:
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%s: expected bool, got %T", p, v)
		}
	case schema.TypeInt64:
		n, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("%s: expected integer, got %T", p, v)
		}
		if _, err := n.Int64(); err != nil {
			return fmt.Errorf("%s: not a 64-bit integer", p)
		}
	case schema.TypeNumber:
		n, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("%s: expected number, got %T", p, v)
		}
		if _, ok := new(big.Float).SetString(string(n)); !ok {
			return fmt.Errorf("%s: invalid number", p)
		}
	case schema.TypeList, schema.TypeSet:
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: expected array, got %T", p, v)
		}
		for i, e := range arr {
			if e == nil {
				if !strict {
					continue
				}
				return fmt.Errorf("%s/%d: collection elements must not be null", p, i)
			}
			if err := checkElemMode(a, t.Element, e, fmt.Sprintf("%s/%d", p, i), strict); err != nil {
				return err
			}
		}
	case schema.TypeMap:
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected object, got %T", p, v)
		}
		for k, e := range m {
			if e == nil {
				if !strict {
					continue
				}
				return fmt.Errorf("%s/%s: map values must not be null", p, k)
			}
			if err := checkElemMode(a, t.Element, e, p+"/"+k, strict); err != nil {
				return err
			}
		}
	case schema.TypeObject:
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected object, got %T", p, v)
		}
		if a != nil && a.Type == schema.TypeNested {
			return checkObjectMode(a.Attributes, m, p, strict)
		}
		for k, e := range m {
			ft, ok := t.Fields[k]
			if !ok {
				return fmt.Errorf("%s/%s: unknown object field", p, k)
			}
			if err := checkValueMode(nil, ft, e, p+"/"+k, strict); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%s: unsupported type %q", p, t.Type)
	}
	return nil
}

// checkElem checks a collection element; elements of nested collections
// are objects validated against the nested attributes.
func checkElem(a *schema.Attribute, t *schema.TypeSpec, e any, p string) error {
	return checkElemMode(a, t, e, p, true)
}

func checkElemMode(a *schema.Attribute, t *schema.TypeSpec, e any, p string, strict bool) error {
	if a != nil && a.Type == schema.TypeNested {
		m, ok := e.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected object, got %T", p, e)
		}
		return checkObjectMode(a.Attributes, m, p, strict)
	}
	return checkValueMode(nil, t, e, p, strict)
}

// checkInput type-checks a request object (config, planned or prior)
// against the schema, so mistyped input fails as invalid_argument at the
// boundary rather than surfacing later as an invalid handler result.
func checkInput(attrs map[string]*schema.Attribute, o value.Object, what string) error {
	if o.IsNull() {
		return nil
	}
	v, err := decodeGeneric(o.JSON())
	if err != nil {
		return InvalidArgument("", "Malformed request", what+": "+err.Error())
	}
	m, ok := v.(map[string]any)
	if !ok {
		return InvalidArgument("", "Malformed request", what+" must be a JSON object")
	}
	if err := checkObjectMode(attrs, m, "", false); err != nil {
		return InvalidArgument("", "Request does not match the contract", what+": "+err.Error())
	}
	return nil
}

// checkConsistent verifies that every known planned value, at any depth,
// is returned unchanged, and reports the deepest differing element. Elements
// that are unknown in the plan are skipped. For data sources (config
// input), null computed attributes are outputs and are skipped too.
func checkConsistent(attrs map[string]*schema.Attribute, planned value.Object, stateRaw json.RawMessage, nullComputedIsOutput bool) (*mismatch, error) {
	if planned.IsNull() {
		return nil, nil
	}
	sv, err := decodeGeneric(stateRaw)
	if err != nil {
		return nil, err
	}
	sm, _ := sv.(map[string]any)
	return firstMismatch(attrs, planned, sm, nullComputedIsOutput), nil
}

func hasUnknownBelow(o value.Object, ptr string) bool {
	for _, u := range o.UnknownPaths() {
		if strings.HasPrefix(u, ptr+"/") {
			return true
		}
	}
	return false
}

// equalValues compares wire values: numbers numerically, sets ignoring order.
func equalValues(t *schema.TypeSpec, a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch t.Type {
	case schema.TypeNumber, schema.TypeInt64:
		an, ok1 := a.(json.Number)
		bn, ok2 := b.(json.Number)
		if !ok1 || !ok2 {
			return false
		}
		af, ok1 := new(big.Float).SetString(string(an))
		bf, ok2 := new(big.Float).SetString(string(bn))
		return ok1 && ok2 && af.Cmp(bf) == 0
	case schema.TypeList:
		aa, ok1 := a.([]any)
		ba, ok2 := b.([]any)
		if !ok1 || !ok2 || len(aa) != len(ba) {
			return false
		}
		for i := range aa {
			if !equalValues(t.Element, aa[i], ba[i]) {
				return false
			}
		}
		return true
	case schema.TypeSet:
		aa, ok1 := a.([]any)
		ba, ok2 := b.([]any)
		if !ok1 || !ok2 || len(aa) != len(ba) {
			return false
		}
		return equalStrings(canonicalElems(aa), canonicalElems(ba))
	case schema.TypeMap:
		am, ok1 := a.(map[string]any)
		bm, ok2 := b.(map[string]any)
		if !ok1 || !ok2 || len(am) != len(bm) {
			return false
		}
		for k, av := range am {
			bv, ok := bm[k]
			if !ok || !equalValues(t.Element, av, bv) {
				return false
			}
		}
		return true
	case schema.TypeObject:
		am, ok1 := a.(map[string]any)
		bm, ok2 := b.(map[string]any)
		if !ok1 || !ok2 {
			return false
		}
		for k, ft := range t.Fields {
			if !equalValues(ft, am[k], bm[k]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

func canonicalElems(arr []any) []string {
	out := make([]string, len(arr))
	for i, e := range arr {
		b, _ := json.Marshal(e)
		c, _, err := schema.CanonicalJSON(b)
		if err != nil {
			c = b
		}
		out[i] = string(c)
	}
	sort.Strings(out)
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// pendingOr turns a *PendingError from an async resource into a 202-style
// response; any other error goes through handlerError.
func pendingOr(rt *resourceType, typeID string, herr error, planned value.Object) (*protocol.ResourceResponse, error) {
	var p *PendingError
	if !errors.As(herr, &p) {
		return nil, handlerError(herr)
	}
	if rt.poller == nil || !rt.def.Lifecycle.Async {
		return nil, Errorf(protocol.CodeContractViolation, "handler for %q returned a pending operation, but the resource does not declare lifecycle.async", typeID)
	}
	if p.ID == "" {
		return nil, Errorf(protocol.CodeContractViolation, "handler for %q returned a pending operation without an id", typeID)
	}
	resp := &protocol.ResourceResponse{Operation: &protocol.Operation{ID: p.ID, Message: p.Message}}
	if p.PollAfter > 0 {
		resp.Operation.PollAfter = int((p.PollAfter + time.Second - 1) / time.Second)
	}
	if p.State != nil {
		// A partial state is best effort: merge known planned values and
		// drop it if it still does not conform (for example a required
		// value that is unknown until apply).
		if raw, err := partialState(rt.def.Attributes, p.State, planned); err == nil {
			resp.State = raw
			if priv, err := encodePrivate(p.Private); err == nil {
				resp.Private = priv
			}
		}
	}
	return resp, nil
}

func partialState(attrs map[string]*schema.Attribute, state any, planned value.Object) (json.RawMessage, error) {
	b, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	v, err := decodeGeneric(b)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("partial state must be a JSON object")
	}
	if !planned.IsNull() {
		pm, err := planned.Map()
		if err == nil {
			for name, pv := range pm {
				if m[name] == nil && pv != nil && !planned.IsUnknown("/"+name) && !hasUnknownBelow(planned, "/"+name) {
					m[name] = pv
				}
			}
		}
	}
	return encodeState(attrs, m, true)
}

// CheckResourceState validates a gateway's resource state against a
// definition the way the SDK validates handler results: no unknown
// attributes, correct types, no null required values or null collection
// elements. It returns the state with absent attributes filled with null.
// Conformance tooling uses it to check gateways written in any language.
func CheckResourceState(def *schema.Resource, raw json.RawMessage) (json.RawMessage, error) {
	return encodeState(def.Attributes, json.RawMessage(raw), true)
}

// CheckDataSourceState is CheckResourceState for data sources.
func CheckDataSourceState(def *schema.DataSource, raw json.RawMessage) (json.RawMessage, error) {
	return encodeState(def.Attributes, json.RawMessage(raw), false)
}

// CheckPlannedPreserved reports whether every known top-level value of
// planned (with unknownPaths) is returned unchanged in state, at any depth.
func CheckPlannedPreserved(attrs map[string]*schema.Attribute, planned json.RawMessage, unknownPaths []string, state json.RawMessage) error {
	p, err := value.FromJSON(planned, unknownPaths)
	if err != nil {
		return err
	}
	m, err := checkConsistent(attrs, p, state, false)
	if err != nil {
		return err
	}
	if m != nil {
		return fmt.Errorf("planned value changed at %s: %s", m.Pointer, m.detail())
	}
	return nil
}
