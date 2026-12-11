package schema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Level classifies a change between two contracts.
type Level string

const (
	// Breaking changes fail existing configurations, state or imports.
	Breaking Level = "breaking"
	// Warning changes keep working but change behaviour users will
	// notice, such as new plan diffs or replacements.
	Warning Level = "warning"
	// Info changes are compatible: additions, documentation, loosened
	// validation.
	Info Level = "info"
)

// Change is one difference between two Link definitions.
type Change struct {
	Level   Level  `json:"level"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (c Change) String() string {
	return fmt.Sprintf("%-8s %s: %s", strings.ToUpper(string(c.Level)), c.Path, c.Message)
}

// Diff compares two Link definitions and reports what changes for users
// moving from old to new, most severe first. It is the basis of
// `terralink diff`, meant for CI on Link repositories.
func Diff(old, new *Document) []Change {
	d := &differ{}
	if old.Link.ID != new.Link.ID {
		d.add(Breaking, "link.id", "changed from %q to %q: this is a different Link, and every type name changes", old.Link.ID, new.Link.ID)
	}
	for _, v := range old.Protocol.Versions {
		if !slices.Contains(new.Protocol.Versions, v) {
			d.add(Breaking, "protocol.versions", "protocol version %q is no longer supported", v)
		}
	}
	for _, id := range keys(old.Resources, new.Resources) {
		d.resource("resources."+id, old.Resources[id], new.Resources[id])
	}
	for _, id := range keys(old.DataSources, new.DataSources) {
		d.dataSource("data_sources."+id, old.DataSources[id], new.DataSources[id])
	}
	ol, nl := old.Link, new.Link
	ol.Version, nl.Version = "", ""
	if old.Link.ID == new.Link.ID && !reflect.DeepEqual(ol, nl) {
		d.add(Info, "link", "documentation changed")
	}
	d.version(contractChanged(old, new), old.Link.Version, new.Link.Version)
	sort.SliceStable(d.changes, func(i, j int) bool { return rank(d.changes[i].Level) < rank(d.changes[j].Level) })
	return d.changes
}

// contractChanged reports whether the contract parts of two documents
// differ, ignoring the version and documentation (ADR 0013).
func contractChanged(old, new *Document) bool {
	return contractDigestWithoutVersion(old) != contractDigestWithoutVersion(new)
}

func contractDigestWithoutVersion(doc *Document) string {
	c := *doc
	c.Link.Version = ""
	raw, err := json.Marshal(&c)
	if err != nil {
		return ""
	}
	_, digest, err := CanonicalJSON(raw)
	if err != nil {
		return ""
	}
	return digest
}

// HasBreaking reports whether any change is breaking.
func HasBreaking(changes []Change) bool {
	return slices.ContainsFunc(changes, func(c Change) bool { return c.Level == Breaking })
}

func rank(l Level) int {
	switch l {
	case Breaking:
		return 0
	case Warning:
		return 1
	}
	return 2
}

type differ struct{ changes []Change }

func (d *differ) add(l Level, path, format string, args ...any) {
	d.changes = append(d.changes, Change{Level: l, Path: path, Message: fmt.Sprintf(format, args...)})
}

func keys[V any](a, b map[string]V) []string {
	seen := map[string]bool{}
	for k := range a {
		seen[k] = true
	}
	for k := range b {
		seen[k] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (d *differ) version(contractChanged bool, oldV, newV string) {
	if contractChanged && oldV == newV {
		d.add(Warning, "link.version", "the definition changed but the version is still %q; bump it so users can tell the contracts apart", newV)
	}
	if !HasBreaking(d.changes) {
		return
	}
	om, ok1 := major(oldV)
	nm, ok2 := major(newV)
	if ok1 && ok2 && om >= 1 && nm <= om {
		d.add(Breaking, "link.version", "%s → %s does not increase the major version, but the changes above are breaking", oldV, newV)
	}
}

func major(v string) (int, bool) {
	m, _, _ := strings.Cut(strings.TrimPrefix(v, "v"), ".")
	n, err := strconv.Atoi(m)
	return n, err == nil
}

func (d *differ) resource(path string, o, n *Resource) {
	switch {
	case n == nil:
		d.add(Breaking, path, "resource type removed: Terraform cannot read or destroy existing instances. Publish a `removed` tombstone first and drop the type in a later major version")
		return
	case o == nil:
		d.add(Info, path, "resource type added")
		return
	case n.Removed != nil && o.Removed == nil:
		d.add(Breaking, path, "resource type tombstoned: create, update and import now fail; existing instances can only be destroyed or forgotten")
		return
	}
	if n.SchemaVersion < o.SchemaVersion {
		d.add(Breaking, path+".schema_version", "decreased from %d to %d: state written by the old contract cannot be read", o.SchemaVersion, n.SchemaVersion)
	}
	if !slices.Equal(o.Identity.Attributes, n.Identity.Attributes) {
		d.add(Breaking, path+".identity", "identity attributes changed from %v to %v: import IDs and resource identities change", o.Identity.Attributes, n.Identity.Attributes)
	}
	if o.Lifecycle.Import && !n.Lifecycle.Import {
		d.add(Breaking, path+".lifecycle.import", "import is no longer supported")
	}
	if o.Lifecycle.Update && !n.Lifecycle.Update {
		d.add(Warning, path+".lifecycle.update", "in-place updates are no longer supported: every configuration change now replaces the resource")
	}
	if !o.Lifecycle.Update && n.Lifecycle.Update {
		d.add(Info, path+".lifecycle.update", "in-place updates are now supported")
	}
	if !o.Lifecycle.DetachOnDelete && n.Lifecycle.DetachOnDelete {
		d.add(Warning, path+".lifecycle.detach_on_delete", "destroying an instance now only detaches it: the object remains in the service")
	}
	if o.Lifecycle.DetachOnDelete && !n.Lifecycle.DetachOnDelete {
		d.add(Warning, path+".lifecycle.detach_on_delete", "destroying an instance now deletes the object instead of only detaching it")
	}
	if !reflect.DeepEqual(lifecycleRest(o.Lifecycle), lifecycleRest(n.Lifecycle)) {
		d.add(Info, path+".lifecycle", "recovery or consistency settings changed (async, idempotent_create, natural_key or read_after_write)")
	}
	if o.Deprecation == nil && n.Deprecation != nil {
		d.add(Info, path, "deprecated: %s", n.Deprecation.Message)
	}
	if !reflect.DeepEqual(o.Docs, n.Docs) {
		d.add(Info, path+".docs", "documentation changed")
	}
	mig := migrationsSince(n, o.SchemaVersion)
	d.attributes(path+".attributes", o.Attributes, n.Attributes, true, mig)
}

func lifecycleRest(l Lifecycle) Lifecycle {
	l.Update, l.Import, l.DetachOnDelete = false, false, false
	return l
}

// migrated lists what migrations newer than a schema version do.
type migrated struct {
	renamed map[string]string // from -> to
	dropped map[string]bool
	present bool
}

func migrationsSince(r *Resource, from int64) migrated {
	m := migrated{renamed: map[string]string{}, dropped: map[string]bool{}}
	for _, mg := range r.Migrations {
		if mg.From < from {
			continue
		}
		m.present = true
		for _, op := range mg.Ops {
			switch {
			case op.Rename != nil:
				m.renamed[op.Rename.From] = op.Rename.To
			case op.Drop != nil:
				m.dropped[op.Drop.Attribute] = true
			}
		}
	}
	return m
}

func configurable(a *Attribute) bool { return a.Required || a.Optional }

func (d *differ) attributes(path string, o, n map[string]*Attribute, resource bool, mig migrated) {
	for _, name := range keys(o, n) {
		p := path + "." + name
		oa, na := o[name], n[name]
		switch {
		case na == nil:
			what := "references to it"
			if configurable(oa) {
				what = "configurations that set it and references to it"
			}
			level := Breaking
			if !configurable(oa) {
				level = Warning
			}
			if to, ok := mig.renamed[name]; ok {
				d.add(level, p, "renamed to %q (state is migrated); %s must be updated", to, what)
			} else if mig.dropped[name] {
				d.add(level, p, "removed (state is migrated); %s fail", what)
			} else {
				d.add(level, p, "removed; %s fail", what)
			}
		case oa == nil:
			if na.Required {
				d.add(Breaking, p, "new required attribute: existing configurations must set it")
			} else {
				d.add(Info, p, "attribute added")
			}
		default:
			d.attribute(p, oa, na, resource)
		}
	}
}

func shape(a *Attribute) string {
	b, _ := json.Marshal(struct {
		Type    string
		Element *TypeSpec
		Fields  map[string]*TypeSpec
		Nesting string
	}{a.Type, a.Element, a.Fields, a.Nesting})
	return string(b)
}

func (d *differ) attribute(p string, o, n *Attribute, resource bool) {
	if shape(o) != shape(n) {
		d.add(Breaking, p, "type changed: state and configurations written for the old type no longer decode")
		return
	}
	if n.Type == TypeNested {
		d.attributes(p+".attributes", o.Attributes, n.Attributes, resource, migrated{})
	}
	switch {
	case n.Required && !o.Required:
		d.add(Breaking, p, "now required: configurations that omit it fail")
	case o.Required && !n.Required:
		d.add(Info, p, "no longer required")
	}
	if configurable(o) && !configurable(n) {
		d.add(Breaking, p, "no longer configurable: configurations that set it fail")
	}
	if resource && o.Computed && !n.Computed && configurable(n) {
		d.add(Warning, p, "no longer computed: instances whose value was chosen by the service now plan a change unless it is configured")
	}
	if o.Sensitive && !n.Sensitive {
		d.add(Warning, p, "no longer sensitive: values now appear in plan output and logs")
	}
	if o.WriteOnly != n.WriteOnly {
		d.add(Breaking, p, "write_only changed: values move between configuration-only and state")
	}
	if !o.ReplaceOnChange && n.ReplaceOnChange {
		d.add(Warning, p, "changes now replace the resource")
	}
	if o.ReplaceOnChange && !n.ReplaceOnChange {
		d.add(Info, p, "changes are now applied in place")
	}
	if !reflect.DeepEqual(o.KeepPrior, n.KeepPrior) {
		switch {
		case n.KeepPrior == nil:
			d.add(Info, p+".keep_prior", "removed: the value shows as (known after apply) again whenever the resource changes")
		case o.KeepPrior == nil:
			d.add(Info, p+".keep_prior", "added: the prior value is kept at plan time while the attribute is not configured")
		default:
			d.add(Info, p+".keep_prior", "unless_changed changed from %v to %v", o.KeepPrior.UnlessChanged, n.KeepPrior.UnlessChanged)
		}
	}
	if !reflect.DeepEqual(o.Default, n.Default) {
		d.add(Warning, p, "default changed from %s to %s: instances that do not set it plan an update", jsonText(o.Default), jsonText(n.Default))
	}
	if level, msg := validatorChange(o.Validators, n.Validators); msg != "" {
		d.add(level, p+".validators", "%s", msg)
	}
	if o.Deprecation == nil && n.Deprecation != nil {
		d.add(Info, p, "deprecated: %s", n.Deprecation.Message)
	}
	if o.Description != n.Description || o.DescriptionMD != n.DescriptionMD || o.Example != n.Example {
		d.add(Info, p, "documentation changed")
	}
}

func jsonText(v any) string {
	if v == nil {
		return "none"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// validatorChange reports tightened validation as a warning (existing
// configurations may stop validating) and loosened validation as info.
func validatorChange(o, n *Validators) (Level, string) {
	if reflect.DeepEqual(o, n) {
		return "", ""
	}
	if o == nil {
		o = &Validators{}
	}
	if n == nil {
		n = &Validators{}
	}
	tightened := lower(o.MinLength, n.MinLength) || higher(o.MaxLength, n.MaxLength) ||
		lower(o.Min, n.Min) || higher(o.Max, n.Max) ||
		lower(o.MinItems, n.MinItems) || higher(o.MaxItems, n.MaxItems) ||
		(o.Pattern != n.Pattern && n.Pattern != "")
	for _, v := range o.OneOf {
		if len(n.OneOf) > 0 && !slices.Contains(n.OneOf, v) {
			tightened = true
		}
	}
	if len(o.OneOf) == 0 && len(n.OneOf) > 0 {
		tightened = true
	}
	if tightened {
		return Warning, "validation tightened: existing configurations may no longer validate"
	}
	if reflect.DeepEqual(stripDocs(o), stripDocs(n)) {
		return Info, "documentation of allowed values changed"
	}
	return Info, "validation loosened"
}

func stripDocs(v *Validators) Validators {
	c := *v
	c.OneOfDocs = nil
	return c
}

// lower reports whether a lower bound was added or raised.
func lower(o, n *int64) bool { return n != nil && (o == nil || *n > *o) }

// higher reports whether an upper bound was added or lowered.
func higher(o, n *int64) bool { return n != nil && (o == nil || *n < *o) }

func (d *differ) dataSource(path string, o, n *DataSource) {
	switch {
	case n == nil:
		d.add(Breaking, path, "data source removed: configurations that use it fail")
		return
	case o == nil:
		d.add(Info, path, "data source added")
		return
	}
	if o.Deprecation == nil && n.Deprecation != nil {
		d.add(Info, path, "deprecated: %s", n.Deprecation.Message)
	}
	if !reflect.DeepEqual(o.Docs, n.Docs) {
		d.add(Info, path+".docs", "documentation changed")
	}
	d.attributes(path+".attributes", o.Attributes, n.Attributes, false, migrated{})
}
