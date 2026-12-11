// Package schema defines the TerraLink Link definition format
// ("terralink.schema/v1"): the declarative, versioned document a Link
// publishes to describe its Terraform resources and data sources.
//
// A Document is plain data. It can be built in Go (see Builder in package
// link), parsed from JSON with Parse, validated with Validate, and
// serialized deterministically with Canonical / Pretty. The contract digest
// of a Document is the SHA-256 of the RFC 8785 (JCS) canonical JSON form of
// its contract form: the document without its documentation members
// (ADR 0013, see ContractForm).
package schema

// FormatV1 is the only supported document format identifier.
const FormatV1 = "terralink.schema/v1"

// ProtocolV1 is the runtime protocol version identifier defined by this module.
const ProtocolV1 = "1"

// Document is a complete, self-contained Link definition.
type Document struct {
	// Format must be FormatV1.
	Format string `json:"format"`
	// Link identifies and documents the Link.
	Link LinkInfo `json:"link"`
	// Protocol lists the runtime protocol versions the Link's gateway speaks.
	Protocol ProtocolInfo `json:"protocol"`
	// Resources maps a resource type id (for example "widget") to its definition.
	Resources map[string]*Resource `json:"resources,omitempty"`
	// DataSources maps a data source type id to its definition.
	DataSources map[string]*DataSource `json:"data_sources,omitempty"`
}

// LinkInfo identifies a Link and carries Link-level documentation.
type LinkInfo struct {
	// ID is the stable machine identifier, ^[a-z][a-z0-9]{0,31}$ (no underscores).
	ID string `json:"id"`
	// Name is the human-readable name, for example "Foo Link".
	Name string `json:"name"`
	// Version is the Link's schema version (semantic version, for example "1.2.0").
	Version string `json:"version"`
	// Summary is a one-line plain-text description.
	Summary string `json:"summary,omitempty"`
	// DescriptionMD is a longer Markdown description.
	DescriptionMD string `json:"description_md,omitempty"`
	// Homepage is an informational URL.
	Homepage string `json:"homepage,omitempty"`
	// Support describes where users get help.
	Support *Support `json:"support,omitempty"`
	// AuthNotesMD explains, in Markdown, how a Terraform user obtains the
	// credentials to put in the provider block "headers". TerraLink itself
	// never interprets authentication.
	AuthNotesMD string `json:"auth_notes_md,omitempty"`
	// RuntimeHint is an informational suggestion of the runtime endpoint.
	// The provider NEVER uses it to send requests; it only appears in docs.
	RuntimeHint string `json:"runtime_hint,omitempty"`
}

// Support describes where to get help for a Link.
type Support struct {
	URL     string `json:"url,omitempty"`
	Contact string `json:"contact,omitempty"`
}

// ProtocolInfo lists supported runtime protocol versions.
type ProtocolInfo struct {
	Versions []string `json:"versions"`
}

// Docs is documentation metadata shared by resources and data sources.
type Docs struct {
	// Summary is a one-line plain-text description (used as Terraform Description).
	Summary string `json:"summary,omitempty"`
	// DescriptionMD is Markdown (used as Terraform MarkdownDescription).
	DescriptionMD string `json:"description_md,omitempty"`
	// Category groups types in generated documentation.
	Category string `json:"category,omitempty"`
	// Examples are HCL usage examples written with the default "tl" prefix.
	Examples []Example `json:"examples,omitempty"`
	// Notes are callouts rendered in generated documentation.
	Notes []Note `json:"notes,omitempty"`
	// SeeAlso lists related URLs.
	SeeAlso []string `json:"see_also,omitempty"`
}

// Example is a titled HCL example.
type Example struct {
	Title string `json:"title,omitempty"`
	HCL   string `json:"hcl"`
}

// Note is a documentation callout.
type Note struct {
	// Kind is "note" or "warning".
	Kind string `json:"kind"`
	MD   string `json:"md"`
}

// Deprecation marks a type or attribute as deprecated.
type Deprecation struct {
	Message      string `json:"message"`
	Since        string `json:"since,omitempty"`
	RemovalAfter string `json:"removal_after,omitempty"`
	Replacement  string `json:"replacement,omitempty"`
}

// Resource defines a managed resource type.
type Resource struct {
	Docs Docs `json:"docs,omitzero"`
	// SchemaVersion is the Terraform state schema version for this type.
	// Bump it together with a Migration when the stored state shape changes.
	SchemaVersion int64 `json:"schema_version,omitempty"`
	// Identity describes how instances are identified and imported.
	Identity Identity `json:"identity"`
	// Lifecycle declares which operations and semantics the gateway supports.
	Lifecycle Lifecycle `json:"lifecycle"`
	// Attributes are the top-level attributes.
	Attributes map[string]*Attribute `json:"attributes"`
	// Deprecation, when set, marks the whole type deprecated.
	Deprecation *Deprecation `json:"deprecation,omitempty"`
	// Migrations upgrade stored state from older SchemaVersions.
	Migrations []Migration `json:"migrations,omitempty"`
	// Removed tombstones a type that is no longer offered. Terraform cannot
	// even read state for an unknown type, so removed types keep their last
	// attributes and only allow refresh, destroy and "terraform state rm".
	Removed *Removed `json:"removed,omitempty"`
}

// Removed marks a tombstoned resource type.
type Removed struct {
	Message string `json:"message"`
	Since   string `json:"since,omitempty"`
}

// Identity declares the attributes that identify a resource instance.
type Identity struct {
	// Attributes are top-level attribute names that together identify an
	// instance (usually a single computed "id").
	Attributes []string `json:"attributes"`
	// ImportIDDescription documents the format of the import ID string.
	ImportIDDescription string `json:"import_id_description,omitempty"`
}

// Lifecycle declares the operations and semantics a resource supports.
type Lifecycle struct {
	// Update is true when in-place updates are supported. When false, every
	// change to a non-computed attribute requires replacement.
	Update bool `json:"update"`
	// Import is true when "terraform import" / import blocks are supported.
	Import bool `json:"import"`
	// IdempotentCreate is true when the gateway honors idempotency keys on
	// create, making create retries safe.
	IdempotentCreate bool `json:"idempotent_create,omitempty"`
	// NaturalKey lists attributes that uniquely identify an instance before
	// it has an ID; used to recover from ambiguous create failures.
	NaturalKey []string `json:"natural_key,omitempty"`
	// ReadAfterWrite is a Go duration ("30s") during which a not_found read
	// right after a write is retried (eventual consistency).
	ReadAfterWrite string `json:"read_after_write,omitempty"`
	// Async is true when operations may return a pending operation to poll.
	Async bool `json:"async,omitempty"`
	// DetachOnDelete is true when delete only removes TerraLink's management
	// (a link, an attachment, an ownership record) and the underlying
	// object remains, so a read after delete may still find it.
	DetachOnDelete bool `json:"detach_on_delete,omitempty"`
}

// DataSource defines a read-only lookup.
type DataSource struct {
	Docs        Docs                  `json:"docs,omitzero"`
	Attributes  map[string]*Attribute `json:"attributes"`
	Deprecation *Deprecation          `json:"deprecation,omitempty"`
}

// Migration upgrades state stored at version From to version From+1.
type Migration struct {
	From int64         `json:"from"`
	Ops  []MigrationOp `json:"ops"`
}

// MigrationOp is one declarative state transformation. Exactly one field is set.
type MigrationOp struct {
	Rename     *RenameOp     `json:"rename,omitempty"`
	Drop       *DropOp       `json:"drop,omitempty"`
	SetDefault *SetDefaultOp `json:"set_default,omitempty"`
}

// RenameOp renames a top-level attribute in stored state.
type RenameOp struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DropOp removes a top-level attribute from stored state.
type DropOp struct {
	Attribute string `json:"attribute"`
}

// SetDefaultOp sets a top-level attribute when it is absent or null.
type SetDefaultOp struct {
	Attribute string `json:"attribute"`
	Value     any    `json:"value"`
}
