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

	var state, private any
	switch op {
	case protocol.OpCreate:
		resp, herr := rt.handler.Create(ctx, &CreateRequest{RequestInfo: info, IdempotencyKey: req.IdempotencyKey, Config: config, Planned: planned})
		if herr != nil {
			return nil, handlerError(herr)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeInternal, "create handler returned no response")
		}
		state, private = resp.State, resp.Private
	case protocol.OpRead:
		resp, herr := rt.handler.Read(ctx, &ReadRequest{RequestInfo: info, Prior: prior, Private: req.Private})
		if herr != nil {
			return nil, handlerError(herr)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeInternal, "read handler returned no response")
		}
		state, private = resp.State, resp.Private
	case protocol.OpUpdate:
		if !rt.def.Lifecycle.Update {
			return nil, Errorf(protocol.CodeUnsupported, "resource type %q does not support in-place update", typeID)
		}
		resp, herr := rt.handler.Update(ctx, &UpdateRequest{RequestInfo: info, Config: config, Planned: planned, Prior: prior, Private: req.Private})
		if herr != nil {
			return nil, handlerError(herr)
		}
		if resp == nil {
			return nil, Errorf(protocol.CodeInternal, "update handler returned no response")
		}
		state, private = resp.State, resp.Private
	case protocol.OpDelete:
		if herr := rt.handler.Delete(ctx, &DeleteRequest{RequestInfo: info, Prior: prior, Private: req.Private}); herr != nil && !IsNotFound(herr) {
			return nil, handlerError(herr)
		}
		return &protocol.ResourceResponse{}, nil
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
			return nil, Errorf(protocol.CodeInternal, "import handler returned no response")
		}
		state, private = resp.State, resp.Private
	default:
		return nil, Errorf(protocol.CodeUnsupported, "unknown resource operation %q", op)
	}

	raw, err := encodeState(rt.def.Attributes, state, true)
	if err != nil {
		return nil, Errorf(protocol.CodeInternal, "%s handler for %q returned invalid state: %v", op, typeID, err)
	}
	if op == protocol.OpCreate || op == protocol.OpUpdate {
		if err := checkConsistent(rt.def.Attributes, planned, raw, false); err != nil {
			return nil, Errorf(protocol.CodeInternal, "%s handler for %q changed a planned value: %v", op, typeID, err)
		}
	}
	privRaw, err := encodePrivate(private)
	if err != nil {
		return nil, Errorf(protocol.CodeInternal, "%s handler for %q returned invalid private data: %v", op, typeID, err)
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
	resp, herr := dt.handler.Read(ctx, &DataSourceReadRequest{RequestInfo: RequestInfo{Contract: req.Contract, RequestID: req.RequestID}, Config: config})
	if herr != nil {
		return nil, handlerError(herr)
	}
	if resp == nil {
		return nil, Errorf(protocol.CodeInternal, "data source handler returned no response")
	}
	raw, err := encodeState(dt.def.Attributes, resp.State, false)
	if err != nil {
		return nil, Errorf(protocol.CodeInternal, "data source handler for %q returned invalid state: %v", typeID, err)
	}
	if err := checkConsistent(dt.def.Attributes, config, raw, true); err != nil {
		return nil, Errorf(protocol.CodeInternal, "data source handler for %q changed a configured value: %v", typeID, err)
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
			if a.Required {
				return fmt.Errorf("%s: required attribute is null", p)
			}
			continue
		}
		if err := checkProtocolValue(a, a.Spec(), v, p); err != nil {
			return err
		}
	}
	return nil
}

// checkProtocolValue type-checks a wire value. Unlike schema defaults, wire
// numbers are JSON numbers.
func checkProtocolValue(a *schema.Attribute, t *schema.TypeSpec, v any, p string) error {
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
			return fmt.Errorf("%s: %s is not a 64-bit integer", p, n)
		}
	case schema.TypeNumber:
		n, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("%s: expected number, got %T", p, v)
		}
		if _, ok := new(big.Float).SetString(string(n)); !ok {
			return fmt.Errorf("%s: invalid number %s", p, n)
		}
	case schema.TypeList, schema.TypeSet:
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: expected array, got %T", p, v)
		}
		for i, e := range arr {
			if e == nil {
				return fmt.Errorf("%s/%d: collection elements must not be null", p, i)
			}
			if err := checkElem(a, t.Element, e, fmt.Sprintf("%s/%d", p, i)); err != nil {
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
				return fmt.Errorf("%s/%s: map values must not be null", p, k)
			}
			if err := checkElem(a, t.Element, e, p+"/"+k); err != nil {
				return err
			}
		}
	case schema.TypeObject:
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected object, got %T", p, v)
		}
		if a != nil && a.Type == schema.TypeNested {
			return checkObject(a.Attributes, m, p)
		}
		for k, e := range m {
			ft, ok := t.Fields[k]
			if !ok {
				return fmt.Errorf("%s/%s: unknown object field", p, k)
			}
			if err := checkProtocolValue(nil, ft, e, p+"/"+k); err != nil {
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
	if a != nil && a.Type == schema.TypeNested {
		m, ok := e.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected object, got %T", p, e)
		}
		return checkObject(a.Attributes, m, p)
	}
	return checkProtocolValue(nil, t, e, p)
}

// checkConsistent verifies that every known planned top-level value is
// returned unchanged. Attributes containing unknown values are skipped. For
// data sources (config input), null computed attributes are outputs and are
// skipped too.
func checkConsistent(attrs map[string]*schema.Attribute, planned value.Object, stateRaw json.RawMessage, nullComputedIsOutput bool) error {
	if planned.IsNull() {
		return nil
	}
	pm, err := planned.Map()
	if err != nil {
		return err
	}
	sv, err := decodeGeneric(stateRaw)
	if err != nil {
		return err
	}
	sm := sv.(map[string]any)
	for _, name := range sortedKeys(attrs) {
		ptr := "/" + name
		if planned.IsUnknown(ptr) || hasUnknownBelow(planned, ptr) {
			continue
		}
		pv, present := pm[name]
		if !present || (nullComputedIsOutput && pv == nil && attrs[name].Computed) {
			continue
		}
		if !equalValues(attrs[name].Spec(), pv, sm[name]) {
			return fmt.Errorf("attribute %q: planned %s, returned %s", name, short(pv), short(sm[name]))
		}
	}
	return nil
}

func hasUnknownBelow(o value.Object, ptr string) bool {
	for _, u := range o.UnknownPaths() {
		if strings.HasPrefix(u, ptr+"/") {
			return true
		}
	}
	return false
}

func short(v any) string {
	b, _ := json.Marshal(v)
	if len(b) > 80 {
		return string(b[:77]) + "..."
	}
	return string(b)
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
