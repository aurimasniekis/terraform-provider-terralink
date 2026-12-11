package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// numberPrecision matches Terraform's arbitrary-precision numbers.
const numberPrecision = 512

// toWire converts a Terraform object value into protocol JSON. Unknown
// values are encoded as null and their locations returned as RFC 6901 JSON
// Pointers. Attributes named in skip (top-level) are omitted.
func toWire(v tftypes.Value, skip map[string]bool) (json.RawMessage, []string, error) {
	if v.IsNull() {
		return nil, nil, nil
	}
	var unknown []string
	g, err := toGeneric(v, "", &unknown, skip)
	if err != nil {
		return nil, nil, err
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(unknown)
	return raw, unknown, nil
}

func toGeneric(v tftypes.Value, ptr string, unknown *[]string, skip map[string]bool) (any, error) {
	if !v.IsKnown() {
		*unknown = append(*unknown, ptr)
		return nil, nil
	}
	if v.IsNull() {
		return nil, nil
	}
	t := v.Type()
	switch {
	case t.Is(tftypes.String):
		var s string
		if err := v.As(&s); err != nil {
			return nil, err
		}
		return s, nil
	case t.Is(tftypes.Bool):
		var b bool
		if err := v.As(&b); err != nil {
			return nil, err
		}
		return b, nil
	case t.Is(tftypes.Number):
		f := new(big.Float)
		if err := v.As(&f); err != nil {
			return nil, err
		}
		return json.Number(formatNumber(f)), nil
	case t.Is(tftypes.List{}), t.Is(tftypes.Set{}), t.Is(tftypes.Tuple{}):
		var elems []tftypes.Value
		if err := v.As(&elems); err != nil {
			return nil, err
		}
		out := make([]any, len(elems))
		for i, e := range elems {
			g, err := toGeneric(e, ptr+"/"+strconv.Itoa(i), unknown, nil)
			if err != nil {
				return nil, err
			}
			out[i] = g
		}
		return out, nil
	case t.Is(tftypes.Map{}), t.Is(tftypes.Object{}):
		var m map[string]tftypes.Value
		if err := v.As(&m); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			if skip[k] {
				continue
			}
			g, err := toGeneric(e, ptr+"/"+escapePointer(k), unknown, nil)
			if err != nil {
				return nil, err
			}
			out[k] = g
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported Terraform type %s", t)
}

func formatNumber(f *big.Float) string {
	if f.IsInt() {
		return f.Text('f', 0)
	}
	return f.Text('g', -1)
}

func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// fromWire converts protocol JSON into a Terraform value of type t. Object
// attributes missing from the JSON become null; unexpected attributes are
// rejected (the frozen contract defines the complete shape).
func fromWire(raw json.RawMessage, t tftypes.Type) (tftypes.Value, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var g any
	if err := dec.Decode(&g); err != nil {
		return tftypes.Value{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return fromGeneric(g, t, "")
}

func fromGeneric(g any, t tftypes.Type, ptr string) (tftypes.Value, error) {
	if g == nil {
		return tftypes.NewValue(t, nil), nil
	}
	where := ptr
	if where == "" {
		where = "/"
	}
	switch {
	case t.Is(tftypes.String):
		s, ok := g.(string)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("%s: expected string, got %s", where, kind(g))
		}
		return tftypes.NewValue(t, s), nil
	case t.Is(tftypes.Bool):
		b, ok := g.(bool)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("%s: expected bool, got %s", where, kind(g))
		}
		return tftypes.NewValue(t, b), nil
	case t.Is(tftypes.Number):
		n, ok := g.(json.Number)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("%s: expected number, got %s", where, kind(g))
		}
		f, _, err := big.ParseFloat(string(n), 10, numberPrecision, big.ToNearestEven)
		if err != nil {
			return tftypes.Value{}, fmt.Errorf("%s: invalid number %s", where, n)
		}
		return tftypes.NewValue(t, f), nil
	case t.Is(tftypes.List{}) || t.Is(tftypes.Set{}):
		arr, ok := g.([]any)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("%s: expected array, got %s", where, kind(g))
		}
		var et tftypes.Type
		if l, ok := t.(tftypes.List); ok {
			et = l.ElementType
		} else {
			et = t.(tftypes.Set).ElementType
		}
		elems := make([]tftypes.Value, len(arr))
		for i, e := range arr {
			if e == nil {
				return tftypes.Value{}, fmt.Errorf("%s/%d: collection elements must not be null", ptr, i)
			}
			v, err := fromGeneric(e, et, ptr+"/"+strconv.Itoa(i))
			if err != nil {
				return tftypes.Value{}, err
			}
			elems[i] = v
		}
		return tftypes.NewValue(t, elems), nil
	case t.Is(tftypes.Map{}):
		m, ok := g.(map[string]any)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("%s: expected object, got %s", where, kind(g))
		}
		et := t.(tftypes.Map).ElementType
		out := make(map[string]tftypes.Value, len(m))
		for k, e := range m {
			if e == nil {
				return tftypes.Value{}, fmt.Errorf("%s/%s: map values must not be null", ptr, escapePointer(k))
			}
			v, err := fromGeneric(e, et, ptr+"/"+escapePointer(k))
			if err != nil {
				return tftypes.Value{}, err
			}
			out[k] = v
		}
		return tftypes.NewValue(t, out), nil
	case t.Is(tftypes.Object{}):
		m, ok := g.(map[string]any)
		if !ok {
			return tftypes.Value{}, fmt.Errorf("%s: expected object, got %s", where, kind(g))
		}
		ot := t.(tftypes.Object)
		for k := range m {
			if _, ok := ot.AttributeTypes[k]; !ok {
				return tftypes.Value{}, fmt.Errorf("%s/%s: attribute is not part of the frozen contract", ptr, escapePointer(k))
			}
		}
		out := make(map[string]tftypes.Value, len(ot.AttributeTypes))
		for k, at := range ot.AttributeTypes {
			v, err := fromGeneric(m[k], at, ptr+"/"+escapePointer(k))
			if err != nil {
				return tftypes.Value{}, err
			}
			out[k] = v
		}
		return tftypes.NewValue(t, out), nil
	}
	return tftypes.Value{}, fmt.Errorf("%s: unsupported Terraform type %s", where, t)
}

func kind(g any) string {
	switch g.(type) {
	case string:
		return "string"
	case bool:
		return "bool"
	case json.Number:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", g)
}

// withAttr returns a copy of an object value with one top-level attribute
// replaced.
func withAttr(obj tftypes.Value, name string, v tftypes.Value) (tftypes.Value, error) {
	var m map[string]tftypes.Value
	if err := obj.As(&m); err != nil {
		return tftypes.Value{}, err
	}
	cp := make(map[string]tftypes.Value, len(m))
	for k, e := range m {
		cp[k] = e
	}
	cp[name] = v
	return tftypes.NewValue(obj.Type(), cp), nil
}

// getAttr returns a top-level attribute of a known, non-null object value.
func getAttr(obj tftypes.Value, name string) (tftypes.Value, bool) {
	if !obj.IsKnown() || obj.IsNull() {
		return tftypes.Value{}, false
	}
	var m map[string]tftypes.Value
	if err := obj.As(&m); err != nil {
		return tftypes.Value{}, false
	}
	v, ok := m[name]
	return v, ok
}

// inconsistency is a planned value that a gateway response changed. Its
// Pointer names the deepest differing element; the values are kept so the
// diagnostic can print them (redacted for sensitive attributes).
type inconsistency struct {
	Pointer  string
	Reason   string
	Planned  tftypes.Value
	Returned tftypes.Value
}

func (e *inconsistency) Error() string {
	return displayPath(e.Pointer) + ": " + e.Reason
}

func inconsistent(ptr, reason string, planned, returned tftypes.Value) *inconsistency {
	return &inconsistency{Pointer: ptr, Reason: reason, Planned: planned, Returned: returned}
}

// checkConsistent verifies that every known value in planned is unchanged in
// actual, mirroring Terraform's own "inconsistent result after apply" rule
// so failures can be reported with the Link and attribute named. A failure
// is an *inconsistency at the deepest differing element.
func checkConsistent(planned, actual tftypes.Value, path string) error {
	if !planned.IsKnown() {
		return nil
	}
	if planned.IsNull() {
		if !actual.IsNull() {
			return inconsistent(path, "planned null, gateway returned a value", planned, actual)
		}
		return nil
	}
	if actual.IsNull() || !actual.IsKnown() {
		return inconsistent(path, "planned a value, gateway returned null", planned, actual)
	}
	t := planned.Type()
	switch {
	case t.Is(tftypes.List{}) || t.Is(tftypes.Tuple{}):
		var pe, ae []tftypes.Value
		_ = planned.As(&pe)
		_ = actual.As(&ae)
		if len(pe) != len(ae) {
			return inconsistent(path, fmt.Sprintf("planned %d elements, gateway returned %d", len(pe), len(ae)), planned, actual)
		}
		for i := range pe {
			if err := checkConsistent(pe[i], ae[i], path+"/"+strconv.Itoa(i)); err != nil {
				return err
			}
		}
		return nil
	case t.Is(tftypes.Map{}) || t.Is(tftypes.Object{}):
		var pm, am map[string]tftypes.Value
		_ = planned.As(&pm)
		_ = actual.As(&am)
		if t.Is(tftypes.Map{}) && len(pm) != len(am) {
			return inconsistent(path, fmt.Sprintf("planned %d map entries, gateway returned %d", len(pm), len(am)), planned, actual)
		}
		keys := make([]string, 0, len(pm))
		for k := range pm {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			av, ok := am[k]
			if !ok {
				return inconsistent(path+"/"+escapePointer(k), "missing from gateway response", pm[k], tftypes.NewValue(pm[k].Type(), nil))
			}
			if err := checkConsistent(pm[k], av, path+"/"+escapePointer(k)); err != nil {
				return err
			}
		}
		return nil
	case t.Is(tftypes.Set{}):
		if !planned.IsFullyKnown() {
			return nil
		}
		if !planned.Equal(actual) {
			return inconsistent(path, "planned set differs from the gateway response", planned, actual)
		}
		return nil
	}
	if !planned.Equal(actual) {
		return inconsistent(path, "the gateway returned a different value than planned", planned, actual)
	}
	return nil
}

// maxPrintedValue caps how much of a collection is printed in a diagnostic.
const maxPrintedValue = 2048

// sensitivePlaceholder replaces the values of sensitive and write-only
// attributes in diagnostics.
const sensitivePlaceholder = "(sensitive value)"

// describe renders a planned/returned pair for a diagnostic. Scalars are
// printed in full and collections capped. A pointer under a sensitive or
// write-only attribute, or one whose safe prefix is shorter than the pointer
// (a map key or set position below such an attribute), prints the placeholder
// for both sides, including null: even nullness is not revealed.
func (e *inconsistency) describe(attrs map[string]*schema.Attribute) string {
	w := walkPointerFull(path.Empty(), attrs, e.Pointer)
	if w.redact || len(w.safe) < len(e.Pointer) {
		return "planned " + sensitivePlaceholder + ", returned " + sensitivePlaceholder
	}
	return fmt.Sprintf("planned %s, returned %s", displayValue(e.Planned, attrs, e.Pointer), displayValue(e.Returned, attrs, e.Pointer))
}

// safePointer is the pointer cut at the first sensitive or write-only
// attribute, so map keys below it are never printed.
func (e *inconsistency) safePointer(attrs map[string]*schema.Attribute) string {
	return walkPointerFull(path.Empty(), attrs, e.Pointer).safe
}

func displayValue(v tftypes.Value, attrs map[string]*schema.Attribute, ptr string) string {
	switch {
	case !v.IsKnown():
		return "(unknown)"
	case v.IsNull():
		return "null"
	}
	raw, _, err := toWire(v, nil)
	if err != nil {
		return "(unprintable value)"
	}
	raw, ok := redactWire(raw, attrs, ptr)
	if !ok {
		return sensitivePlaceholder
	}
	s := string(raw)
	if len(s) > maxPrintedValue && !v.Type().Is(tftypes.String) && !v.Type().Is(tftypes.Number) && !v.Type().Is(tftypes.Bool) {
		cut := maxPrintedValue
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return fmt.Sprintf("%s... (truncated, %d bytes)", s[:cut], len(s))
	}
	return s
}

func displayPath(p string) string {
	if p == "" {
		return "value"
	}
	return "attribute " + strings.ReplaceAll(strings.TrimPrefix(p, "/"), "/", ".")
}

// redactWire replaces every sensitive or write-only field, at any depth,
// inside the wire JSON of the value found at ptr. Scalars are returned as
// they are. It reports false when the value cannot be redacted safely.
func redactWire(raw []byte, attrs map[string]*schema.Attribute, ptr string) ([]byte, bool) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, false
	}
	switch v.(type) {
	case map[string]any, []any:
	default:
		return raw, true
	}
	a, inElem := attrAt(attrs, ptr)
	if a == nil {
		// Not resolvable to a schema attribute: do not print structure.
		return nil, false
	}
	var out any
	if inElem {
		out = redactObjectValue(a.Attributes, v)
	} else {
		out = redactAttrValue(a, v)
	}
	b, err := json.Marshal(out)
	return b, err == nil
}

// attrAt resolves a JSON Pointer to the attribute whose value (or, with
// inElem, one element of whose nested collection) lives there.
func attrAt(attrs map[string]*schema.Attribute, ptr string) (*schema.Attribute, bool) {
	unescape := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~") }
	parts := strings.Split(strings.TrimPrefix(ptr, "/"), "/")
	a := attrs[unescape(parts[0])]
	if a == nil {
		return nil, false
	}
	inElem := false
	for _, seg := range parts[1:] {
		if a.Type != schema.TypeNested {
			return a, false
		}
		if inElem || a.Nesting == schema.NestingSingle || a.Nesting == "" {
			child := a.Attributes[unescape(seg)]
			if child == nil {
				return nil, false
			}
			a, inElem = child, false
			continue
		}
		if a.Nesting == schema.NestingSet {
			return a, false
		}
		inElem = true
	}
	return a, inElem
}

func redactAttrValue(a *schema.Attribute, v any) any {
	if v == nil {
		return nil
	}
	if a.Sensitive || a.WriteOnly {
		return sensitivePlaceholder
	}
	if a.Type != schema.TypeNested {
		return v
	}
	switch a.Nesting {
	case schema.NestingList, schema.NestingSet:
		arr, ok := v.([]any)
		if !ok {
			return sensitivePlaceholder
		}
		out := make([]any, len(arr))
		for i, e := range arr {
			out[i] = redactObjectValue(a.Attributes, e)
		}
		return out
	case schema.NestingMap:
		m, ok := v.(map[string]any)
		if !ok {
			return sensitivePlaceholder
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			out[k] = redactObjectValue(a.Attributes, e)
		}
		return out
	}
	return redactObjectValue(a.Attributes, v)
}

func redactObjectValue(attrs map[string]*schema.Attribute, v any) any {
	if v == nil {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		if _, isArr := v.([]any); isArr {
			return sensitivePlaceholder
		}
		return v
	}
	out := make(map[string]any, len(m))
	for k, e := range m {
		if sub := attrs[k]; sub != nil {
			out[k] = redactAttrValue(sub, e)
		} else {
			out[k] = sensitivePlaceholder
		}
	}
	return out
}
