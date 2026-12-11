// Package link is the core of the TerraLink Go SDK: it registers a Link's
// resource and data source definitions together with their handlers, and
// freezes them into an immutable contract.
//
// Lifecycle:
//
//	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})
//	l.Resource("widget", widgetSchema, widgetHandler)   // registration phase
//	frozen, err := l.Freeze()                           // validated, digested, immutable
//	gateway.New(frozen)                                 // serve it
//	frozen.ExportFile("dist/foo.schema.json")           // or publish it statically
//
// After Freeze every registration method returns ErrFrozen, and a Frozen
// value exposes only copies of its definitions.
package link

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Info identifies a Link. It becomes the "link" section of the schema.
type Info = schema.LinkInfo

// Link collects definitions and handlers before Freeze. It is safe for
// concurrent use, but registration normally happens once at startup.
type Link struct {
	mu          sync.Mutex
	frozen      bool
	doc         *schema.Document
	resources   map[string]ResourceHandler
	dataSources map[string]DataSourceHandler
	errs        []error
}

// New starts a Link definition.
func New(info Info) *Link {
	return &Link{
		doc: &schema.Document{
			Format:      schema.FormatV1,
			Link:        info,
			Protocol:    schema.ProtocolInfo{Versions: []string{protocol.Version}},
			Resources:   map[string]*schema.Resource{},
			DataSources: map[string]*schema.DataSource{},
		},
		resources:   map[string]ResourceHandler{},
		dataSources: map[string]DataSourceHandler{},
	}
}

// Load starts a Link from an existing schema document (for example a JSON
// file maintained by hand). Attach handlers with HandleResource and
// HandleDataSource before Freeze.
func Load(document []byte) (*Link, error) {
	p, err := schema.Parse(document)
	if err != nil {
		return nil, err
	}
	l := &Link{doc: p.Document, resources: map[string]ResourceHandler{}, dataSources: map[string]DataSourceHandler{}}
	if l.doc.Resources == nil {
		l.doc.Resources = map[string]*schema.Resource{}
	}
	if l.doc.DataSources == nil {
		l.doc.DataSources = map[string]*schema.DataSource{}
	}
	return l, nil
}

// Resource registers a resource type definition and its handler. The
// definition is copied; later changes to def have no effect.
func (l *Link) Resource(id string, def schema.Resource, h ResourceHandler) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frozen {
		return ErrFrozen
	}
	if _, dup := l.doc.Resources[id]; dup {
		return l.fail(fmt.Errorf("terralink: resource %q registered twice", id))
	}
	if h == nil {
		return l.fail(fmt.Errorf("terralink: resource %q has a nil handler", id))
	}
	l.doc.Resources[id] = cloneResource(&def)
	l.resources[id] = h
	return nil
}

// DataSource registers a data source definition and its handler.
func (l *Link) DataSource(id string, def schema.DataSource, h DataSourceHandler) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frozen {
		return ErrFrozen
	}
	if _, dup := l.doc.DataSources[id]; dup {
		return l.fail(fmt.Errorf("terralink: data source %q registered twice", id))
	}
	if h == nil {
		return l.fail(fmt.Errorf("terralink: data source %q has a nil handler", id))
	}
	l.doc.DataSources[id] = cloneDataSource(&def)
	l.dataSources[id] = h
	return nil
}

// HandleResource attaches a handler to a resource defined by Load.
func (l *Link) HandleResource(id string, h ResourceHandler) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frozen {
		return ErrFrozen
	}
	if _, ok := l.doc.Resources[id]; !ok {
		return l.fail(fmt.Errorf("terralink: resource %q is not defined in the schema", id))
	}
	if h == nil {
		return l.fail(fmt.Errorf("terralink: resource %q has a nil handler", id))
	}
	l.resources[id] = h
	return nil
}

// HandleDataSource attaches a handler to a data source defined by Load.
func (l *Link) HandleDataSource(id string, h DataSourceHandler) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frozen {
		return ErrFrozen
	}
	if _, ok := l.doc.DataSources[id]; !ok {
		return l.fail(fmt.Errorf("terralink: data source %q is not defined in the schema", id))
	}
	if h == nil {
		return l.fail(fmt.Errorf("terralink: data source %q has a nil handler", id))
	}
	l.dataSources[id] = h
	return nil
}

func (l *Link) fail(err error) error {
	l.errs = append(l.errs, err)
	return err
}

// Freeze validates the definitions, checks that every type has a suitable
// handler, computes the contract digest and returns the immutable result.
// After Freeze (successful or not) the Link rejects further registration.
func (l *Link) Freeze() (*Frozen, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.frozen {
		return nil, ErrFrozen
	}
	l.frozen = true
	if len(l.errs) > 0 {
		return nil, fmt.Errorf("terralink: registration failed: %w", l.errs[0])
	}
	doc := l.doc.Clone()
	if len(doc.Resources) == 0 {
		doc.Resources = nil
	}
	if len(doc.DataSources) == 0 {
		doc.DataSources = nil
	}
	parsed, err := schema.Encode(doc)
	if err != nil {
		return nil, err
	}
	f := &Frozen{
		parsed:      parsed,
		resources:   map[string]*resourceType{},
		dataSources: map[string]*dataSourceType{},
	}
	for id, def := range parsed.Document.Resources {
		h, ok := l.resources[id]
		if !ok {
			return nil, fmt.Errorf("terralink: resource %q has no handler", id)
		}
		imp, isImporter := h.(Importer)
		if def.Lifecycle.Import && !isImporter {
			return nil, fmt.Errorf("terralink: resource %q declares lifecycle.import but its handler does not implement link.Importer", id)
		}
		poller, isPoller := h.(Poller)
		if def.Lifecycle.Async && !isPoller {
			return nil, fmt.Errorf("terralink: resource %q declares lifecycle.async but its handler does not implement link.Poller", id)
		}
		finder, isFinder := h.(Finder)
		if len(def.Lifecycle.NaturalKey) > 0 && !isFinder {
			return nil, fmt.Errorf("terralink: resource %q declares lifecycle.natural_key but its handler does not implement link.Finder", id)
		}
		f.resources[id] = &resourceType{def: def, handler: h, importer: imp, poller: poller, finder: finder}
	}
	for id, def := range parsed.Document.DataSources {
		h, ok := l.dataSources[id]
		if !ok {
			return nil, fmt.Errorf("terralink: data source %q has no handler", id)
		}
		f.dataSources[id] = &dataSourceType{def: def, handler: h}
	}
	return f, nil
}

// Frozen is an immutable, validated Link contract with its handlers.
type Frozen struct {
	parsed      *schema.Parsed
	resources   map[string]*resourceType
	dataSources map[string]*dataSourceType
}

type resourceType struct {
	def      *schema.Resource
	handler  ResourceHandler
	importer Importer
	poller   Poller
	finder   Finder
}

type dataSourceType struct {
	def     *schema.DataSource
	handler DataSourceHandler
}

// ID returns the Link id.
func (f *Frozen) ID() string { return f.parsed.Document.Link.ID }

// Name returns the human-readable Link name.
func (f *Frozen) Name() string { return f.parsed.Document.Link.Name }

// Version returns the Link schema version.
func (f *Frozen) Version() string { return f.parsed.Document.Link.Version }

// Digest returns the contract digest ("sha256:<hex>").
func (f *Frozen) Digest() string { return f.parsed.Digest }

// Contract returns the protocol contract identifier.
func (f *Frozen) Contract() protocol.Contract {
	return protocol.Contract{Link: f.ID(), Version: f.Version(), Digest: f.Digest()}
}

// Document returns a deep copy of the schema document.
func (f *Frozen) Document() *schema.Document { return f.parsed.Document.Clone() }

// Canonical returns a copy of the RFC 8785 canonical bytes of the whole
// document. The digest covers its contract form, without documentation
// (see schema.ContractForm).
func (f *Frozen) Canonical() []byte { return append([]byte(nil), f.parsed.Canonical...) }

// Pretty returns the deterministic export form of the schema document.
func (f *Frozen) Pretty() []byte { return f.parsed.Pretty() }

// ResourceTypes returns the sorted resource type ids.
func (f *Frozen) ResourceTypes() []string { return sortedKeys(f.resources) }

// DataSourceTypes returns the sorted data source type ids.
func (f *Frozen) DataSourceTypes() []string { return sortedKeys(f.dataSources) }

// ExportFile writes the deterministic schema document to path atomically
// (temporary file + rename), creating parent directories as needed. The
// output is byte-for-byte identical to what the gateway serves.
func (f *Frozen) ExportFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("terralink: export: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".terralink-export-*")
	if err != nil {
		return fmt.Errorf("terralink: export: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(f.Pretty()); err != nil {
		tmp.Close()
		return fmt.Errorf("terralink: export: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("terralink: export: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("terralink: export: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("terralink: export: %w", err)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func cloneResource(r *schema.Resource) *schema.Resource {
	d := &schema.Document{Resources: map[string]*schema.Resource{"x": r}}
	return d.Clone().Resources["x"]
}

func cloneDataSource(r *schema.DataSource) *schema.DataSource {
	d := &schema.Document{DataSources: map[string]*schema.DataSource{"x": r}}
	return d.Clone().DataSources["x"]
}
