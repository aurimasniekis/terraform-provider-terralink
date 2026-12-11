package schema

// Type names used in Attribute.Type and TypeSpec.Type.
const (
	TypeString = "string"
	TypeBool   = "bool"
	TypeInt64  = "int64"
	TypeNumber = "number"
	TypeList   = "list"
	TypeSet    = "set"
	TypeMap    = "map"
	TypeObject = "object"
	// TypeNested declares nested attributes (see Attribute.Nesting).
	TypeNested = "nested"
)

// Nesting modes for TypeNested attributes.
const (
	NestingSingle = "single"
	NestingList   = "list"
	NestingSet    = "set"
	NestingMap    = "map"
)

// TypeSpec describes a value type without attribute behaviour. It is used
// for collection element types and object field types.
type TypeSpec struct {
	Type string `json:"type"`
	// Element is the element type of list, set and map.
	Element *TypeSpec `json:"element,omitempty"`
	// Fields are the field types of an object.
	Fields map[string]*TypeSpec `json:"fields,omitempty"`
}

// Attribute declares one Terraform attribute.
//
// Exactly one of Required, Optional, Computed (or Optional+Computed) must be
// set, following Terraform semantics:
//
//   - Required: must be configured; never set by the Link.
//   - Optional: may be configured; when unset the Link must return null.
//   - Computed: set only by the Link.
//   - Optional+Computed: configured value wins; when unset the Link decides.
type Attribute struct {
	// Type is one of the Type* constants.
	Type string `json:"type"`
	// Element is the element type for list, set and map attributes.
	Element *TypeSpec `json:"element,omitempty"`
	// Fields are the field types for object attributes.
	Fields map[string]*TypeSpec `json:"fields,omitempty"`
	// Nesting is the nesting mode for TypeNested attributes.
	Nesting string `json:"nesting,omitempty"`
	// Attributes are the nested attributes for TypeNested attributes.
	Attributes map[string]*Attribute `json:"attributes,omitempty"`

	Required bool `json:"required,omitempty"`
	Optional bool `json:"optional,omitempty"`
	Computed bool `json:"computed,omitempty"`

	// Stable marks a computed value that never changes after creation
	// (for example an ID). The provider keeps the prior value during plan
	// instead of showing "(known after apply)".
	Stable bool `json:"stable,omitempty"`
	// KeepPrior keeps the prior state value at plan time while the attribute
	// is not configured, instead of "(known after apply)". Only top-level,
	// computed resource attributes without Stable, Default or WriteOnly
	// qualify. See KeepPrior.
	KeepPrior *KeepPrior `json:"keep_prior,omitempty"`
	// Sensitive redacts the value in Terraform UI output. It does NOT keep
	// the value out of Terraform state.
	Sensitive bool `json:"sensitive,omitempty"`
	// WriteOnly values are sent to the gateway in config on create and
	// update but never stored in plan or state (Terraform >= 1.11). Only
	// top-level, configurable, non-set resource attributes without a
	// default or ReplaceOnChange qualify.
	WriteOnly bool `json:"write_only,omitempty"`
	// ReplaceOnChange forces resource replacement when the value changes.
	ReplaceOnChange bool `json:"replace_on_change,omitempty"`
	// Default is a static default used when the attribute is not configured.
	// Requires Optional+Computed. Numbers of type "number" are JSON strings
	// to preserve precision; int64 values are JSON integers.
	Default any `json:"default,omitempty"`

	// Validators are static constraints checked during terraform validate.
	Validators *Validators `json:"validators,omitempty"`

	// Description is plain text (terraform-ls hover, provider schema).
	Description string `json:"description,omitempty"`
	// DescriptionMD is Markdown.
	DescriptionMD string `json:"description_md,omitempty"`
	// Example is an example value rendered in documentation.
	Example string `json:"example,omitempty"`
	// Deprecation marks the attribute as deprecated.
	Deprecation *Deprecation `json:"deprecation,omitempty"`
}

// KeepPrior configures Attribute.KeepPrior. The zero value keeps the prior
// value whenever the attribute is not configured.
type KeepPrior struct {
	// UnlessChanged lists other top-level attributes of the same resource.
	// While any of them changes (or is unknown) in the plan, the value is
	// left unknown, because the service derives it from them.
	UnlessChanged []string `json:"unless_changed,omitempty"`
}

// Validators are static, side-effect-free constraints.
type Validators struct {
	// MinLength / MaxLength bound string length in UTF-8 characters.
	MinLength *int64 `json:"min_length,omitempty"`
	MaxLength *int64 `json:"max_length,omitempty"`
	// Pattern is an RE2 regular expression that strings must match.
	Pattern string `json:"pattern,omitempty"`
	// OneOf restricts strings to an enumeration.
	OneOf []string `json:"one_of,omitempty"`
	// OneOfDocs documents enumeration values (key = value, value = Markdown).
	OneOfDocs map[string]string `json:"one_of_docs,omitempty"`
	// Min / Max bound int64 values (inclusive).
	Min *int64 `json:"min,omitempty"`
	Max *int64 `json:"max,omitempty"`
	// MinItems / MaxItems bound collection sizes.
	MinItems *int64 `json:"min_items,omitempty"`
	MaxItems *int64 `json:"max_items,omitempty"`
}
