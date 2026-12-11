package link

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

// maxCollectionPrint caps how much of a collection value is printed when a
// whole collection (rather than one element of it) differs.
const maxCollectionPrint = 2048

// sensitivePlaceholder replaces the value of any sensitive attribute in a
// contract-violation message.
const sensitivePlaceholder = "(sensitive value)"

// mismatch is the deepest element in which a handler result differs from
// the planned (or configured) value.
type mismatch struct {
	// Pointer is a JSON Pointer to the differing element.
	Pointer string
	// Planned and Returned are already redacted and capped for display.
	Planned, Returned string
}

func (m *mismatch) detail() string {
	return fmt.Sprintf("planned %s, returned %s", m.Planned, m.Returned)
}

// violation builds the contract_violation error for this mismatch.
func (m *mismatch) violation(summary string) *Error {
	return &Error{Code: protocol.CodeContractViolation, Summary: summary, Detail: m.detail(), Path: m.Pointer}
}

// walker compares planned and returned wire values.
type walker struct {
	planned value.Object
	// nullComputedIsOutput skips null computed attributes (data source
	// config, where computed attributes are outputs).
	nullComputedIsOutput bool
}

// firstMismatch finds the deepest differing element, in attribute-name
// order, or nil. Elements that are unknown in the plan and write-only
// attributes are skipped; values under sensitive attributes are never
// printed.
func firstMismatch(attrs map[string]*schema.Attribute, planned value.Object, state map[string]any, nullComputedIsOutput bool) *mismatch {
	if planned.IsNull() {
		return nil
	}
	pm, err := planned.Map()
	if err != nil {
		return nil
	}
	w := &walker{planned: planned, nullComputedIsOutput: nullComputedIsOutput}
	for _, name := range sortedKeys(attrs) {
		pv, present := pm[name]
		if !present {
			continue
		}
		if m := w.attr(attrs[name], false, "/"+escapePointer(name), pv, state[name]); m != nil {
			return m
		}
	}
	return nil
}

func (w *walker) attr(a *schema.Attribute, sens bool, ptr string, p, r any) *mismatch {
	if a.WriteOnly {
		return nil
	}
	if w.nullComputedIsOutput && p == nil && a.Computed {
		return nil
	}
	m := w.val(a, a.Spec(), sens || a.Sensitive, ptr, p, r)
	if m != nil && a.Sensitive {
		// Map keys and set positions under a sensitive attribute can be
		// secrets themselves: report at the attribute. The outermost
		// sensitive attribute sets this last as the result unwinds.
		if m.Pointer != ptr {
			// Below the attribute: even null-vs-value would reveal a key.
			m.Planned, m.Returned = sensitivePlaceholder, sensitivePlaceholder
		}
		m.Pointer = ptr
	}
	return m
}

// attrs walks the attributes of a nested object.
func (w *walker) attrs(attrs map[string]*schema.Attribute, sens bool, ptr string, p, r any) *mismatch {
	rd := func(v any) any { return redactObject(attrs, v) }
	pm, ok1 := p.(map[string]any)
	rm, ok2 := r.(map[string]any)
	if !ok1 || !ok2 {
		return w.differ(sens, ptr, p, r, rd)
	}
	for _, name := range sortedKeys(attrs) {
		if m := w.attr(attrs[name], sens, ptr+"/"+escapePointer(name), pm[name], rm[name]); m != nil {
			return m
		}
	}
	return nil
}

// elem walks one element of a collection of a, which may hold nested
// attributes.
func (w *walker) elem(a *schema.Attribute, t *schema.TypeSpec, sens bool, ptr string, p, r any) *mismatch {
	rd := func(v any) any { return v }
	if a != nil && a.Type == schema.TypeNested {
		rd = func(v any) any { return redactObject(a.Attributes, v) }
	}
	if p == nil || r == nil {
		if p == nil && r == nil || w.planned.IsUnknown(ptr) {
			return nil
		}
		return w.differ(sens, ptr, p, r, rd)
	}
	if a != nil && a.Type == schema.TypeNested {
		return w.attrs(a.Attributes, sens, ptr, p, r)
	}
	return w.val(nil, t, sens, ptr, p, r)
}

func (w *walker) val(a *schema.Attribute, t *schema.TypeSpec, sens bool, ptr string, p, r any) *mismatch {
	rd := func(v any) any { return v }
	if a != nil {
		rd = func(v any) any { return redactAttr(a, v) }
	}
	if w.planned.IsUnknown(ptr) {
		return nil
	}
	if p == nil || r == nil {
		if p == nil && r == nil {
			return nil
		}
		return w.differ(sens, ptr, p, r, rd)
	}
	switch t.Type {
	case schema.TypeList:
		pa, ok1 := p.([]any)
		ra, ok2 := r.([]any)
		if !ok1 || !ok2 || len(pa) != len(ra) {
			return w.differ(sens, ptr, p, r, rd)
		}
		for i := range pa {
			if m := w.elem(a, t.Element, sens, fmt.Sprintf("%s/%d", ptr, i), pa[i], ra[i]); m != nil {
				return m
			}
		}
		return nil
	case schema.TypeSet:
		if hasUnknownBelow(w.planned, ptr) || equalValues(t, p, r) {
			return nil
		}
		return w.differ(sens, ptr, p, r, rd)
	case schema.TypeMap:
		pm, ok1 := p.(map[string]any)
		rm, ok2 := r.(map[string]any)
		if !ok1 || !ok2 {
			return w.differ(sens, ptr, p, r, rd)
		}
		for _, k := range sortedKeys(unionKeys(pm, rm)) {
			if m := w.elem(a, t.Element, sens, ptr+"/"+escapePointer(k), pm[k], rm[k]); m != nil {
				return m
			}
		}
		return nil
	case schema.TypeObject:
		if a != nil && a.Type == schema.TypeNested {
			return w.attrs(a.Attributes, sens, ptr, p, r)
		}
		pm, ok1 := p.(map[string]any)
		rm, ok2 := r.(map[string]any)
		if !ok1 || !ok2 {
			return w.differ(sens, ptr, p, r, rd)
		}
		for _, k := range sortedKeys(t.Fields) {
			if m := w.elem(nil, t.Fields[k], sens, ptr+"/"+escapePointer(k), pm[k], rm[k]); m != nil {
				return m
			}
		}
		return nil
	default:
		if equalValues(t, p, r) {
			return nil
		}
		return w.differ(sens, ptr, p, r, rd)
	}
}

// differ records a mismatch. rd replaces every sensitive or write-only
// field inside a collection or object value, at any depth, so that a
// difference reported on a parent element cannot print what a child hides.
func (w *walker) differ(sens bool, ptr string, p, r any, rd func(any) any) *mismatch {
	if !sens {
		p, r = rd(p), rd(r)
	}
	return &mismatch{Pointer: ptr, Planned: display(p, sens), Returned: display(r, sens)}
}

// redactAttr redacts a whole attribute value: the attribute itself, or
// anything sensitive in its nested attributes.
func redactAttr(a *schema.Attribute, v any) any {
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
			out[i] = redactObject(a.Attributes, e)
		}
		return out
	case schema.NestingMap:
		m, ok := v.(map[string]any)
		if !ok {
			return sensitivePlaceholder
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			out[k] = redactObject(a.Attributes, e)
		}
		return out
	}
	return redactObject(a.Attributes, v)
}

// redactObject redacts the fields of one nested object. A value that does
// not have the expected shape is replaced entirely when it is a collection.
func redactObject(attrs map[string]*schema.Attribute, v any) any {
	if v == nil {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		switch v.(type) {
		case map[string]any, []any:
			return sensitivePlaceholder
		}
		return v
	}
	out := make(map[string]any, len(m))
	for k, e := range m {
		if sub := attrs[k]; sub != nil {
			out[k] = redactAttr(sub, e)
		} else {
			// Not in the schema: never print it.
			out[k] = sensitivePlaceholder
		}
	}
	return out
}

// display renders a wire value for a diagnostic: sensitive values are
// replaced, scalars are printed in full and collections are capped.
func display(v any, sensitive bool) string {
	if v == nil {
		return "null"
	}
	if sensitive {
		return sensitivePlaceholder
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "(unprintable value)"
	}
	switch v.(type) {
	case map[string]any, []any:
		if len(b) > maxCollectionPrint {
			cut := maxCollectionPrint
			for cut > 0 && !utf8.RuneStart(b[cut]) {
				cut--
			}
			return fmt.Sprintf("%s... (truncated, %d bytes)", b[:cut], len(b))
		}
	}
	return string(b)
}

func escapePointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}

func unionKeys(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k := range a {
		out[k] = nil
	}
	for k := range b {
		out[k] = nil
	}
	return out
}
