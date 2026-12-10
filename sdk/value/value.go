// Package value represents Terraform attribute values exchanged with a Link.
//
// An Object is an immutable view of a JSON object keyed by attribute name.
// Null attributes are JSON null; values Terraform does not know yet
// ("known after apply") are absent and reported by IsUnknown. Decode and
// Encode convert to and from Go structs using standard `json` tags; use
// pointer fields (or json.Number / Number) when null or precision matter.
package value

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// Object is an immutable attribute object.
type Object struct {
	raw     json.RawMessage
	unknown []string
}

// FromJSON builds an Object from raw JSON and a list of RFC 6901 JSON
// Pointers that are unknown. A nil or "null" raw value yields a null Object.
func FromJSON(raw json.RawMessage, unknownPaths []string) (Object, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return Object{unknown: slices.Clone(unknownPaths)}, nil
	}
	if trimmed[0] != '{' {
		return Object{}, fmt.Errorf("value: expected a JSON object")
	}
	if !json.Valid(trimmed) {
		return Object{}, fmt.Errorf("value: invalid JSON")
	}
	return Object{raw: slices.Clone(trimmed), unknown: slices.Clone(unknownPaths)}, nil
}

// Encode converts a Go value (usually a struct with json tags, or a map)
// into an Object.
func Encode(v any) (Object, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return Object{}, fmt.Errorf("value: encode: %w", err)
	}
	return FromJSON(raw, nil)
}

// MustEncode is Encode that panics on error; for tests and static values.
func MustEncode(v any) Object {
	o, err := Encode(v)
	if err != nil {
		panic(err)
	}
	return o
}

// IsNull reports whether the whole object is null.
func (o Object) IsNull() bool { return len(o.raw) == 0 }

// JSON returns a copy of the raw JSON ("null" for a null object).
func (o Object) JSON() json.RawMessage {
	if o.IsNull() {
		return json.RawMessage("null")
	}
	return slices.Clone(o.raw)
}

// UnknownPaths returns a copy of the unknown JSON Pointers.
func (o Object) UnknownPaths() []string { return slices.Clone(o.unknown) }

// IsUnknown reports whether the attribute at the JSON Pointer (for example
// "/id" or "/settings/size") is unknown, or lies inside an unknown value.
func (o Object) IsUnknown(pointer string) bool {
	for _, u := range o.unknown {
		if u == pointer || strings.HasPrefix(pointer, u+"/") {
			return true
		}
	}
	return false
}

// Decode unmarshals the object into dst (a pointer to a struct or map).
// Unknown attributes decode as their zero value; check IsUnknown.
func (o Object) Decode(dst any) error {
	dec := json.NewDecoder(bytes.NewReader(o.JSON()))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("value: decode: %w", err)
	}
	return nil
}

// Map decodes the object into a generic map (numbers as json.Number).
func (o Object) Map() (map[string]any, error) {
	var m map[string]any
	if err := o.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// Get returns the attribute value at a top-level name, decoded generically,
// and whether it is present and non-null.
func (o Object) Get(name string) (any, bool) {
	m, err := o.Map()
	if err != nil || m == nil {
		return nil, false
	}
	v, ok := m[name]
	return v, ok && v != nil
}

// String returns a top-level string attribute.
func (o Object) String(name string) (string, bool) {
	v, ok := o.Get(name)
	s, isStr := v.(string)
	return s, ok && isStr
}

// Number is an arbitrary-precision decimal for "number" attributes. It
// marshals as a JSON number without loss of precision.
type Number struct {
	f *big.Float
}

// NewNumber parses a decimal string.
func NewNumber(s string) (Number, error) {
	f, ok := new(big.Float).SetPrec(512).SetString(s)
	if !ok {
		return Number{}, fmt.Errorf("value: %q is not a decimal number", s)
	}
	return Number{f: f}, nil
}

// Float returns a copy of the underlying big.Float (nil for the zero Number).
func (n Number) Float() *big.Float {
	if n.f == nil {
		return nil
	}
	return new(big.Float).Copy(n.f)
}

// String formats the number in the shortest exact decimal form.
func (n Number) String() string {
	if n.f == nil {
		return "0"
	}
	return n.f.Text('g', -1)
}

// MarshalJSON implements json.Marshaler.
func (n Number) MarshalJSON() ([]byte, error) { return []byte(n.String()), nil }

// UnmarshalJSON implements json.Unmarshaler.
func (n *Number) UnmarshalJSON(b []byte) error {
	v, err := NewNumber(string(bytes.TrimSpace(b)))
	if err != nil {
		return err
	}
	*n = v
	return nil
}
