package schema

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Structural limits enforced by Validate.
const (
	MaxTypesPerLink        = 512
	MaxAttributesPerType   = 1024
	MaxAttributeDepth      = 16
	MaxReadAfterWrite      = 10 * time.Minute
	maxIdentifierLength    = 64
	maxLinkIdentifierLimit = 32
)

var (
	linkIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)
	typeIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	attrNamePattern = typeIDPattern
	semverPattern   = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z.-]+)?$`)
)

// ReservedAttributePrefix is reserved for attributes TerraLink itself adds
// (for example "terralink_contract").
const ReservedAttributePrefix = "terralink_"

// reservedAttributeNames are Terraform meta-arguments that cannot be used as
// attribute names in resource or data blocks.
var reservedAttributeNames = map[string]bool{
	"count": true, "for_each": true, "provider": true, "depends_on": true,
	"lifecycle": true, "connection": true, "provisioner": true,
}

// Problem is one validation finding, located by a dotted path inside the
// document (for example "resources.widget.attributes.name.type").
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ValidationError lists every problem found in a document.
type ValidationError struct {
	Problems []Problem
}

func (e *ValidationError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "invalid Link schema document (%d problem", len(e.Problems))
	if len(e.Problems) != 1 {
		b.WriteString("s")
	}
	b.WriteString("):")
	for _, p := range e.Problems {
		fmt.Fprintf(&b, "\n  - %s: %s", p.Path, p.Message)
	}
	return b.String()
}

type validator struct {
	problems []Problem
}

func (v *validator) add(path, format string, args ...any) {
	v.problems = append(v.problems, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

// Validate checks a document against every rule of the format. It returns a
// *ValidationError listing all problems, or nil.
func Validate(doc *Document) error {
	v := &validator{}
	v.document(doc)
	if len(v.problems) == 0 {
		return nil
	}
	sort.SliceStable(v.problems, func(i, j int) bool { return v.problems[i].Path < v.problems[j].Path })
	return &ValidationError{Problems: v.problems}
}

func (v *validator) document(doc *Document) {
	if doc == nil {
		v.add("", "document is empty")
		return
	}
	if doc.Format != FormatV1 {
		v.add("format", "must be %q, got %q", FormatV1, doc.Format)
	}
	v.link(&doc.Link)
	if !slices.Contains(doc.Protocol.Versions, ProtocolV1) {
		v.add("protocol.versions", "must include protocol version %q", ProtocolV1)
	}
	if len(doc.Resources)+len(doc.DataSources) == 0 {
		v.add("", "document must define at least one resource or data source")
	}
	if n := len(doc.Resources) + len(doc.DataSources); n > MaxTypesPerLink {
		v.add("", "document defines %d types, more than the limit of %d", n, MaxTypesPerLink)
	}
	for _, id := range sortedMapKeys(doc.Resources) {
		v.resource("resources."+id, id, doc.Resources[id])
	}
	for _, id := range sortedMapKeys(doc.DataSources) {
		v.dataSource("data_sources."+id, id, doc.DataSources[id])
	}
}

func (v *validator) link(l *LinkInfo) {
	if !linkIDPattern.MatchString(l.ID) {
		v.add("link.id", "must match %s (lowercase letters and digits, no underscores, at most %d characters), got %q", linkIDPattern, maxLinkIdentifierLimit, l.ID)
	}
	if strings.TrimSpace(l.Name) == "" {
		v.add("link.name", "must not be empty")
	}
	if !semverPattern.MatchString(l.Version) {
		v.add("link.version", "must be a semantic version like 1.2.0, got %q", l.Version)
	}
}

func (v *validator) typeID(path, id string) {
	if len(id) > maxIdentifierLength || !typeIDPattern.MatchString(id) {
		v.add(path, "type id %q must match %s and be at most %d characters", id, typeIDPattern, maxIdentifierLength)
	}
}

func (v *validator) docs(path string, d *Docs) {
	for i, n := range d.Notes {
		if n.Kind != "note" && n.Kind != "warning" {
			v.add(fmt.Sprintf("%s.notes[%d].kind", path, i), `must be "note" or "warning", got %q`, n.Kind)
		}
		if strings.TrimSpace(n.MD) == "" {
			v.add(fmt.Sprintf("%s.notes[%d].md", path, i), "must not be empty")
		}
	}
	for i, e := range d.Examples {
		if strings.TrimSpace(e.HCL) == "" {
			v.add(fmt.Sprintf("%s.examples[%d].hcl", path, i), "must not be empty")
		}
	}
}

func (v *validator) deprecation(path string, d *Deprecation) {
	if d != nil && strings.TrimSpace(d.Message) == "" {
		v.add(path+".message", "must not be empty")
	}
}

func (v *validator) resource(path, id string, r *Resource) {
	v.typeID(path, id)
	if r == nil {
		v.add(path, "must not be null")
		return
	}
	v.docs(path+".docs", &r.Docs)
	v.deprecation(path+".deprecation", r.Deprecation)
	if r.Removed != nil && strings.TrimSpace(r.Removed.Message) == "" {
		v.add(path+".removed.message", "must not be empty")
	}
	if r.SchemaVersion < 0 {
		v.add(path+".schema_version", "must not be negative")
	}
	count := v.attributes(path+".attributes", r.Attributes, attrContext{resource: true}, 1)
	if count > MaxAttributesPerType {
		v.add(path+".attributes", "defines %d attributes, more than the limit of %d", count, MaxAttributesPerType)
	}

	if len(r.Identity.Attributes) == 0 {
		v.add(path+".identity.attributes", "must name at least one identifying attribute")
	}
	for i, name := range r.Identity.Attributes {
		p := fmt.Sprintf("%s.identity.attributes[%d]", path, i)
		a, ok := r.Attributes[name]
		switch {
		case !ok || a == nil:
			v.add(p, "attribute %q is not defined", name)
		case a.Type != TypeString && a.Type != TypeInt64:
			v.add(p, "identity attribute %q must be a string or int64", name)
		case a.Optional && !a.Computed:
			v.add(p, "identity attribute %q must be required or computed", name)
		case a.WriteOnly:
			v.add(p, "identity attribute %q cannot be write-only", name)
		}
	}
	for i, name := range r.Lifecycle.NaturalKey {
		p := fmt.Sprintf("%s.lifecycle.natural_key[%d]", path, i)
		if a, ok := r.Attributes[name]; !ok || a == nil {
			v.add(p, "attribute %q is not defined", name)
		} else if !a.Required {
			v.add(p, "natural key attribute %q must be required", name)
		} else if a.WriteOnly {
			v.add(p, "natural key attribute %q cannot be write-only", name)
		}
	}
	v.keepPrior(path+".attributes", r.Attributes)
	if r.Lifecycle.ReadAfterWrite != "" {
		d, err := time.ParseDuration(r.Lifecycle.ReadAfterWrite)
		if err != nil || d < 0 || d > MaxReadAfterWrite {
			v.add(path+".lifecycle.read_after_write", "must be a duration between 0s and %s, got %q", MaxReadAfterWrite, r.Lifecycle.ReadAfterWrite)
		}
	}

	seen := map[int64]bool{}
	for i, m := range r.Migrations {
		p := fmt.Sprintf("%s.migrations[%d]", path, i)
		if m.From < 0 || m.From >= r.SchemaVersion {
			v.add(p+".from", "must be in [0, schema_version=%d), got %d", r.SchemaVersion, m.From)
		}
		if seen[m.From] {
			v.add(p+".from", "duplicate migration from version %d", m.From)
		}
		seen[m.From] = true
		if len(m.Ops) == 0 {
			v.add(p+".ops", "must contain at least one operation")
		}
		for j, op := range m.Ops {
			v.migrationOp(fmt.Sprintf("%s.ops[%d]", p, j), op)
		}
	}
}

// keepPrior checks the unless_changed references of a resource's
// keep_prior attributes: they name other, non-write-only top-level
// attributes, without duplicates and without cycles among keep_prior
// attributes.
func (v *validator) keepPrior(path string, attrs map[string]*Attribute) {
	for _, name := range sortedMapKeys(attrs) {
		a := attrs[name]
		if a == nil || a.KeepPrior == nil {
			continue
		}
		seen := map[string]bool{}
		for i, dep := range a.KeepPrior.UnlessChanged {
			p := fmt.Sprintf("%s.%s.keep_prior.unless_changed[%d]", path, name, i)
			d, ok := attrs[dep]
			switch {
			case seen[dep]:
				v.add(p, "duplicate attribute %q", dep)
			case dep == name:
				v.add(p, "an attribute cannot depend on itself")
			case !ok || d == nil:
				v.add(p, "attribute %q is not defined", dep)
			case d.WriteOnly:
				v.add(p, "attribute %q is write-only and always null in a plan", dep)
			}
			seen[dep] = true
		}
	}
	if KeepPriorOrder(attrs) == nil {
		v.add(path, "keep_prior unless_changed references form a cycle")
	}
}

// KeepPriorOrder returns the names of the keep_prior attributes ordered so
// that every attribute comes after the keep_prior attributes it lists in
// unless_changed. It returns nil when the references form a cycle, and an
// empty, non-nil slice when no attribute keeps its prior value.
func KeepPriorOrder(attrs map[string]*Attribute) []string {
	order := []string{}
	state := map[string]int{} // 0 unvisited, 1 in progress, 2 done
	var visit func(name string) bool
	visit = func(name string) bool {
		switch state[name] {
		case 1:
			return false
		case 2:
			return true
		}
		state[name] = 1
		for _, dep := range attrs[name].KeepPrior.UnlessChanged {
			if d := attrs[dep]; d != nil && d.KeepPrior != nil && dep != name && !visit(dep) {
				return false
			}
		}
		state[name] = 2
		order = append(order, name)
		return true
	}
	for _, name := range sortedMapKeys(attrs) {
		if a := attrs[name]; a != nil && a.KeepPrior != nil && !visit(name) {
			return nil
		}
	}
	return order
}

func (v *validator) migrationOp(path string, op MigrationOp) {
	n := 0
	if op.Rename != nil {
		n++
		if !attrNamePattern.MatchString(op.Rename.From) || !attrNamePattern.MatchString(op.Rename.To) {
			v.add(path+".rename", "from and to must be valid attribute names")
		}
	}
	if op.Drop != nil {
		n++
		if !attrNamePattern.MatchString(op.Drop.Attribute) {
			v.add(path+".drop.attribute", "must be a valid attribute name")
		}
	}
	if op.SetDefault != nil {
		n++
		if !attrNamePattern.MatchString(op.SetDefault.Attribute) {
			v.add(path+".set_default.attribute", "must be a valid attribute name")
		}
	}
	if n != 1 {
		v.add(path, "exactly one of rename, drop or set_default must be set")
	}
}

func (v *validator) dataSource(path, id string, d *DataSource) {
	v.typeID(path, id)
	if d == nil {
		v.add(path, "must not be null")
		return
	}
	v.docs(path+".docs", &d.Docs)
	v.deprecation(path+".deprecation", d.Deprecation)
	count := v.attributes(path+".attributes", d.Attributes, attrContext{}, 1)
	if count > MaxAttributesPerType {
		v.add(path+".attributes", "defines %d attributes, more than the limit of %d", count, MaxAttributesPerType)
	}
}

type attrContext struct {
	resource bool
	nested   bool
}

// attributes validates a set of attributes and returns how many it holds,
// recursively.
func (v *validator) attributes(path string, attrs map[string]*Attribute, ctx attrContext, depth int) int {
	if len(attrs) == 0 {
		v.add(path, "must define at least one attribute")
		return 0
	}
	if depth > MaxAttributeDepth {
		v.add(path, "attributes nest deeper than %d levels", MaxAttributeDepth)
		return 0
	}
	count := 0
	for _, name := range sortedMapKeys(attrs) {
		p := path + "." + name
		count++
		if len(name) > maxIdentifierLength || !attrNamePattern.MatchString(name) {
			v.add(p, "attribute name must match %s and be at most %d characters", attrNamePattern, maxIdentifierLength)
		}
		if !ctx.nested && (strings.HasPrefix(name, ReservedAttributePrefix) || reservedAttributeNames[name]) {
			v.add(p, "attribute name %q is reserved by Terraform or TerraLink", name)
		}
		a := attrs[name]
		if a == nil {
			v.add(p, "must not be null")
			continue
		}
		count += v.attribute(p, a, ctx, depth)
	}
	return count
}

func (v *validator) attribute(path string, a *Attribute, ctx attrContext, depth int) int {
	nestedCount := 0
	switch a.Type {
	case TypeString, TypeBool, TypeInt64, TypeNumber:
		v.noShape(path, a)
	case TypeList, TypeSet, TypeMap:
		if a.Element == nil {
			v.add(path+".element", "is required for %s attributes", a.Type)
		} else {
			v.typeSpec(path+".element", a.Element, depth+1)
		}
		if a.Fields != nil || a.Attributes != nil || a.Nesting != "" {
			v.add(path, "%s attributes only accept element", a.Type)
		}
	case TypeObject:
		if len(a.Fields) == 0 {
			v.add(path+".fields", "is required for object attributes")
		}
		for _, f := range sortedMapKeys(a.Fields) {
			if !attrNamePattern.MatchString(f) {
				v.add(path+".fields."+f, "field name must match %s", attrNamePattern)
			}
			if a.Fields[f] == nil {
				v.add(path+".fields."+f, "must not be null")
				continue
			}
			v.typeSpec(path+".fields."+f, a.Fields[f], depth+1)
		}
		if a.Element != nil || a.Attributes != nil || a.Nesting != "" {
			v.add(path, "object attributes only accept fields")
		}
	case TypeNested:
		switch a.Nesting {
		case NestingSingle, NestingList, NestingSet, NestingMap:
		default:
			v.add(path+".nesting", "must be one of single, list, set, map; got %q", a.Nesting)
		}
		if a.Element != nil || a.Fields != nil {
			v.add(path, "nested attributes only accept nesting and attributes")
		}
		nestedCount = v.attributes(path+".attributes", a.Attributes, attrContext{resource: ctx.resource, nested: true}, depth+1)
	default:
		v.add(path+".type", "unknown type %q", a.Type)
		return 0
	}

	// Configurability.
	switch {
	case a.Required && (a.Optional || a.Computed):
		v.add(path, "required attributes cannot also be optional or computed")
	case !a.Required && !a.Optional && !a.Computed:
		v.add(path, "must be required, optional, computed, or optional+computed")
	}
	if a.Stable && !a.Computed {
		v.add(path+".stable", "only computed attributes can be stable")
	}
	if a.WriteOnly {
		switch {
		case !ctx.resource:
			v.add(path+".write_only", "is only valid in resources")
		case ctx.nested:
			v.add(path+".write_only", "only top-level attributes can be write-only")
		case a.Computed:
			v.add(path+".write_only", "write-only attributes cannot be computed: their value never reaches state")
		case a.Default != nil:
			v.add(path+".write_only", "write-only attributes cannot have a default")
		case a.ReplaceOnChange:
			v.add(path+".write_only", "write-only attributes cannot force replacement, because Terraform never sees the previous value; pair the attribute with a version attribute that does")
		case a.Type == TypeSet || a.Type == TypeNested:
			v.add(path+".write_only", "set and nested attributes cannot be write-only")
		}
	}
	if a.KeepPrior != nil {
		switch {
		case !ctx.resource:
			v.add(path+".keep_prior", "is only valid in resources")
		case ctx.nested:
			v.add(path+".keep_prior", "only top-level attributes can keep their prior value")
		case !a.Computed:
			v.add(path+".keep_prior", "requires a computed attribute: configured values are always planned as configured")
		case a.Stable:
			v.add(path+".keep_prior", "is redundant with stable, which already keeps the prior value")
		case a.Default != nil:
			v.add(path+".keep_prior", "cannot be combined with a default: a default already makes the planned value known")
		case a.WriteOnly:
			v.add(path+".keep_prior", "cannot be combined with write_only")
		}
	}
	if a.ReplaceOnChange && !a.Required && !a.Optional {
		v.add(path+".replace_on_change", "only configurable attributes can force replacement")
	}
	if !ctx.resource {
		if a.ReplaceOnChange {
			v.add(path+".replace_on_change", "is only valid in resources")
		}
		if a.Stable {
			v.add(path+".stable", "is only valid in resources")
		}
		if a.Default != nil {
			v.add(path+".default", "is only valid in resources")
		}
	}
	if a.Default != nil {
		if !a.Optional || !a.Computed {
			v.add(path+".default", "requires the attribute to be optional and computed")
		}
		if err := checkValue(a.Spec(), a.Default); err != nil {
			v.add(path+".default", "%v", err)
		}
	}
	v.deprecation(path+".deprecation", a.Deprecation)
	v.validators(path+".validators", a)
	return nestedCount
}

func (v *validator) noShape(path string, a *Attribute) {
	if a.Element != nil || a.Fields != nil || a.Attributes != nil || a.Nesting != "" {
		v.add(path, "%s attributes do not accept element, fields, nesting or attributes", a.Type)
	}
}

func (v *validator) typeSpec(path string, t *TypeSpec, depth int) {
	if depth > MaxAttributeDepth {
		v.add(path, "types nest deeper than %d levels", MaxAttributeDepth)
		return
	}
	switch t.Type {
	case TypeString, TypeBool, TypeInt64, TypeNumber:
		if t.Element != nil || t.Fields != nil {
			v.add(path, "%s types do not accept element or fields", t.Type)
		}
	case TypeList, TypeSet, TypeMap:
		if t.Element == nil {
			v.add(path+".element", "is required for %s types", t.Type)
			return
		}
		v.typeSpec(path+".element", t.Element, depth+1)
	case TypeObject:
		if len(t.Fields) == 0 {
			v.add(path+".fields", "is required for object types")
		}
		for _, f := range sortedMapKeys(t.Fields) {
			if t.Fields[f] == nil {
				v.add(path+".fields."+f, "must not be null")
				continue
			}
			v.typeSpec(path+".fields."+f, t.Fields[f], depth+1)
		}
	default:
		v.add(path+".type", "unknown or unsupported element type %q", t.Type)
	}
}

func (v *validator) validators(path string, a *Attribute) {
	vs := a.Validators
	if vs == nil {
		return
	}
	isString := a.Type == TypeString
	isInt := a.Type == TypeInt64
	isColl := a.Type == TypeList || a.Type == TypeSet || a.Type == TypeMap ||
		(a.Type == TypeNested && a.Nesting != NestingSingle)
	if (vs.MinLength != nil || vs.MaxLength != nil || vs.Pattern != "" || vs.OneOf != nil || vs.OneOfDocs != nil) && !isString {
		v.add(path, "min_length, max_length, pattern and one_of only apply to string attributes")
	}
	if (vs.Min != nil || vs.Max != nil) && !isInt {
		v.add(path, "min and max only apply to int64 attributes")
	}
	if (vs.MinItems != nil || vs.MaxItems != nil) && !isColl {
		v.add(path, "min_items and max_items only apply to collection attributes")
	}
	if vs.Pattern != "" {
		if _, err := regexp.Compile(vs.Pattern); err != nil {
			v.add(path+".pattern", "invalid RE2 regular expression: %v", err)
		}
	}
	checkRange := func(name string, lo, hi *int64, nonNegative bool) {
		if nonNegative && ((lo != nil && *lo < 0) || (hi != nil && *hi < 0)) {
			v.add(path, "%s bounds must not be negative", name)
		}
		if lo != nil && hi != nil && *lo > *hi {
			v.add(path, "%s minimum %d is greater than maximum %d", name, *lo, *hi)
		}
	}
	checkRange("length", vs.MinLength, vs.MaxLength, true)
	checkRange("value", vs.Min, vs.Max, false)
	checkRange("items", vs.MinItems, vs.MaxItems, true)
	seen := map[string]bool{}
	for _, o := range vs.OneOf {
		if seen[o] {
			v.add(path+".one_of", "duplicate value %q", o)
		}
		seen[o] = true
	}
	for k := range vs.OneOfDocs {
		if !seen[k] {
			v.add(path+".one_of_docs."+k, "documents a value that is not in one_of")
		}
	}
}

// Spec returns the attribute's value type as a TypeSpec (nested attributes
// are represented as objects / collections of objects).
func (a *Attribute) Spec() *TypeSpec {
	switch a.Type {
	case TypeNested:
		obj := &TypeSpec{Type: TypeObject, Fields: map[string]*TypeSpec{}}
		for name, na := range a.Attributes {
			if na != nil {
				obj.Fields[name] = na.Spec()
			}
		}
		switch a.Nesting {
		case NestingList:
			return &TypeSpec{Type: TypeList, Element: obj}
		case NestingSet:
			return &TypeSpec{Type: TypeSet, Element: obj}
		case NestingMap:
			return &TypeSpec{Type: TypeMap, Element: obj}
		}
		return obj
	default:
		return &TypeSpec{Type: a.Type, Element: a.Element, Fields: a.Fields}
	}
}

// checkValue verifies that a decoded JSON value conforms to a type.
// Numbers of type "number" must be decimal strings; int64 must be integers.
func checkValue(t *TypeSpec, val any) error {
	if t == nil {
		return fmt.Errorf("type is undefined")
	}
	if val == nil {
		return nil
	}
	switch t.Type {
	case TypeString:
		if _, ok := val.(string); !ok {
			return fmt.Errorf("expected a string, got %T", val)
		}
	case TypeBool:
		if _, ok := val.(bool); !ok {
			return fmt.Errorf("expected a bool, got %T", val)
		}
	case TypeInt64:
		switch n := val.(type) {
		case json.Number:
			if _, err := n.Int64(); err != nil {
				return fmt.Errorf("expected an integer, got %s", n)
			}
		case int, int64, int32:
		default:
			return fmt.Errorf("expected an integer, got %T", val)
		}
	case TypeNumber:
		s, ok := val.(string)
		if !ok {
			return fmt.Errorf("number values must be decimal strings to preserve precision, got %T", val)
		}
		if _, ok := new(big.Float).SetString(s); !ok {
			return fmt.Errorf("%q is not a decimal number", s)
		}
	case TypeList, TypeSet:
		arr, ok := val.([]any)
		if !ok {
			return fmt.Errorf("expected an array, got %T", val)
		}
		for i, e := range arr {
			if err := checkValue(t.Element, e); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
	case TypeMap:
		m, ok := val.(map[string]any)
		if !ok {
			return fmt.Errorf("expected an object, got %T", val)
		}
		for k, e := range m {
			if err := checkValue(t.Element, e); err != nil {
				return fmt.Errorf("[%q]: %w", k, err)
			}
		}
	case TypeObject:
		m, ok := val.(map[string]any)
		if !ok {
			return fmt.Errorf("expected an object, got %T", val)
		}
		for k, e := range m {
			ft, ok := t.Fields[k]
			if !ok {
				return fmt.Errorf("unknown field %q", k)
			}
			if err := checkValue(ft, e); err != nil {
				return fmt.Errorf(".%s: %w", k, err)
			}
		}
	default:
		return fmt.Errorf("unsupported type %q", t.Type)
	}
	return nil
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
