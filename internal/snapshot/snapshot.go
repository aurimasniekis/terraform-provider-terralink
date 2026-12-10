// Package snapshot builds the frozen set of Link contracts a provider
// process serves. Load runs once, before the provider starts serving
// Terraform, and the resulting Snapshot never changes: later edits to
// terralink.hcl, schema files, remote sources or .terralink.cache only
// affect the next provider process.
package snapshot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/cache"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/defs"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/source"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Environment variables controlling resolution.
const (
	EnvRefresh   = "TERRALINK_REFRESH"    // "all" or comma-separated link ids
	EnvOffline   = "TERRALINK_OFFLINE"    // "1"/"true": never use the network
	EnvCacheMode = "TERRALINK_CACHE"      // "readwrite" (default) or "readonly"
	EnvCacheFile = "TERRALINK_CACHE_FILE" // override the cache file path
)

// Origin says where a Link's definition came from in this process.
type Origin string

const (
	OriginFile    Origin = "file"    // local file source
	OriginCache   Origin = "cache"   // .terralink.cache hit
	OriginFetched Origin = "fetched" // downloaded during this initialization
)

// Snapshot is the immutable set of Link contracts for one provider process.
type Snapshot struct {
	prefix     string
	configPath string
	cachePath  string
	links      map[string]*Link
	ids        []string
	warnings   []Warning
}

// Link is one frozen Link contract. Its accessors return copies; the
// definition structs returned by Document are clones and safe to modify.
type Link struct {
	id        string
	source    string
	origin    Origin
	parsed    *schema.Parsed
	resources []string
	dataSrcs  []string
}

// Options configure Load.
type Options struct {
	Getenv  func(string) string
	Cwd     string
	Fetcher source.Fetcher
	Logger  *slog.Logger
}

// Empty returns a snapshot without Links (no terralink.hcl).
func Empty() *Snapshot {
	return &Snapshot{prefix: defs.DefaultPrefix, links: map[string]*Link{}}
}

// Load discovers terralink.hcl, resolves every Link definition and returns
// the frozen snapshot. On any error no partial snapshot is returned.
func Load(ctx context.Context, opts Options) (*Snapshot, error) {
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		opts.Cwd = wd
	}
	if opts.Fetcher == nil {
		opts.Fetcher = source.Default{}
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	path, found, err := defs.Discover(opts.Getenv, opts.Cwd)
	if err != nil {
		return nil, err
	}
	if !found {
		s := Empty()
		s.warnings = append(s.warnings, Warning{"No Link definitions configured", fmt.Sprintf("No %s found in %s and %s is not set, so no Link resource types are available.", defs.FileName, opts.Cwd, defs.EnvConfig)})
		return s, nil
	}
	cfg, err := defs.Load(path, opts.Getenv)
	if err != nil {
		return nil, err
	}
	return build(ctx, cfg, opts)
}

type settings struct {
	offline  bool
	readonly bool
	refresh  map[string]bool
	all      bool
}

func readSettings(getenv func(string) string, cfg *defs.Config) (settings, error) {
	s := settings{refresh: map[string]bool{}}
	switch strings.ToLower(strings.TrimSpace(getenv(EnvOffline))) {
	case "", "0", "false":
	case "1", "true":
		s.offline = true
	default:
		return s, fmt.Errorf("%s must be 1/true or 0/false", EnvOffline)
	}
	switch strings.ToLower(strings.TrimSpace(getenv(EnvCacheMode))) {
	case "", "readwrite":
	case "readonly":
		s.readonly = true
	default:
		return s, fmt.Errorf("%s must be readwrite or readonly", EnvCacheMode)
	}
	known := map[string]bool{}
	for _, l := range cfg.Links {
		known[l.ID] = true
	}
	for _, id := range strings.Split(getenv(EnvRefresh), ",") {
		id = strings.TrimSpace(id)
		switch {
		case id == "":
		case id == "all":
			s.all = true
		case known[id]:
			s.refresh[id] = true
		default:
			return s, fmt.Errorf("%s names link %q, which is not declared in %s", EnvRefresh, id, cfg.Path)
		}
	}
	if s.offline && (s.all || len(s.refresh) > 0) {
		return s, fmt.Errorf("%s and %s cannot be combined", EnvOffline, EnvRefresh)
	}
	return s, nil
}

func build(ctx context.Context, cfg *defs.Config, opts Options) (*Snapshot, error) {
	st, err := readSettings(opts.Getenv, cfg)
	if err != nil {
		return nil, err
	}
	cachePath := filepath.Join(cfg.Dir, cache.FileName)
	if p := opts.Getenv(EnvCacheFile); p != "" {
		if !filepath.IsAbs(p) {
			p = filepath.Join(opts.Cwd, p)
		}
		cachePath = filepath.Clean(p)
	}
	snap := &Snapshot{prefix: cfg.Prefix, configPath: cfg.Path, cachePath: cachePath, links: map[string]*Link{}}

	cf, err := cache.Read(cachePath)
	if err != nil {
		if st.offline || st.readonly || !errors.Is(err, cache.ErrCorrupt) {
			return nil, fmt.Errorf("read %s: %w", cachePath, err)
		}
		snap.warnings = append(snap.warnings, Warning{"Rebuilding " + cache.FileName, fmt.Sprintf("%v. The file will be rebuilt from the configured sources.", err)})
		cf = cache.New()
	}

	resolved := map[string]*schema.Parsed{}
	origins := map[string]Origin{}
	var pending []*defs.Link

	for _, l := range cfg.Links {
		if l.Kind == defs.SourceFile {
			p, err := fetchAndVerify(ctx, opts.Fetcher, l)
			if err != nil {
				return nil, err
			}
			resolved[l.ID], origins[l.ID] = p, OriginFile
			continue
		}
		if st.all || st.refresh[l.ID] {
			pending = append(pending, l)
			continue
		}
		p, ok, err := lookupPinned(cf, l)
		if err != nil {
			if st.offline || st.readonly {
				return nil, err
			}
			snap.warnings = append(snap.warnings, Warning{fmt.Sprintf("Invalid %s entry for link %q", cache.FileName, l.ID), fmt.Sprintf("%v; re-fetching link %q.", err, l.ID)})
		}
		if ok {
			resolved[l.ID], origins[l.ID] = p, OriginCache
			continue
		}
		pending = append(pending, l)
	}

	keep := map[string]bool{}
	for _, l := range cfg.Links {
		if l.Kind == defs.SourceURL {
			keep[l.ID] = true
		}
	}

	if len(pending) > 0 {
		ids := linkIDs(pending)
		if st.offline {
			return nil, fmt.Errorf("%s is set but %s has no usable entry for link(s) %s; run once with network access (or commit the updated %s)", EnvOffline, cache.FileName, ids, cache.FileName)
		}
		if st.readonly {
			return nil, fmt.Errorf("%s=readonly but link(s) %s are missing from or outdated in %s; run terraform once without %s and commit the updated file", EnvCacheMode, ids, cachePath, EnvCacheMode)
		}
		warnings, err := resolvePending(ctx, opts, cachePath, cf, pending, keep, st, resolved, origins)
		snap.warnings = append(snap.warnings, warnings...)
		if err != nil {
			return nil, err
		}
	} else if !st.readonly && !st.offline && len(cf.Links) > 0 && cf.Prune(keep) {
		// Drop entries for Links removed from terralink.hcl.
		if err := writeLocked(ctx, cachePath, func(cur *cache.File) *cache.File { cur.Prune(keep); return cur }); err != nil {
			snap.warnings = append(snap.warnings, Warning{"Could not update " + cache.FileName, fmt.Sprintf("Could not update %s: %v", cachePath, err)})
		}
	}

	for _, l := range cfg.Links {
		p := resolved[l.ID]
		sl := &Link{id: l.ID, source: source.Describe(l), origin: origins[l.ID], parsed: p}
		for id := range p.Document.Resources {
			sl.resources = append(sl.resources, id)
		}
		for id := range p.Document.DataSources {
			sl.dataSrcs = append(sl.dataSrcs, id)
		}
		sort.Strings(sl.resources)
		sort.Strings(sl.dataSrcs)
		snap.links[l.ID] = sl
		snap.ids = append(snap.ids, l.ID)
		opts.Logger.Info("terralink link frozen", "link", l.ID, "version", p.Document.Link.Version, "digest", p.Digest, "origin", string(sl.origin))
	}
	return snap, nil
}

// lookupPinned returns the cache entry for l if it was made for l's source
// and pin and, when l is pinned, actually has the pinned digest. The
// fingerprint only says which source and pin the entry was made for; the
// pin is what the user trusts, so an entry rewritten consistently (document
// and digest together) must not pass.
func lookupPinned(cf *cache.File, l *defs.Link) (*schema.Parsed, bool, error) {
	p, ok, err := cf.Lookup(l.ID, cache.Fingerprint(source.Describe(l), l.Digest))
	if err != nil || !ok {
		return nil, false, err
	}
	if l.Digest != "" && p.Digest != l.Digest {
		return nil, false, fmt.Errorf("%w: entry %q has digest %s, but terralink.hcl pins %s", cache.ErrCorrupt, l.ID, p.Digest, l.Digest)
	}
	return p, true, nil
}

// resolvePending fetches missing entries under the cross-process lock. After
// taking the lock it re-reads the cache, because another provider process
// may have resolved the same Links meanwhile; using its entries keeps all
// concurrent processes on one contract.
func resolvePending(ctx context.Context, opts Options, cachePath string, cf *cache.File, pending []*defs.Link, keep map[string]bool, st settings, resolved map[string]*schema.Parsed, origins map[string]Origin) ([]Warning, error) {
	var warnings []Warning
	unlock, lockErr := cache.Lock(ctx, cachePath)
	if lockErr != nil {
		warnings = append(warnings, Warning{"Could not lock " + cache.FileName, fmt.Sprintf("Could not lock %s (%v); continuing without cross-process coordination.", cachePath, lockErr)})
	} else {
		defer unlock()
		if fresh, err := cache.Read(cachePath); err == nil {
			cf = fresh
		}
	}
	changed := false
	for _, l := range pending {
		fp := cache.Fingerprint(source.Describe(l), l.Digest)
		if !st.all && !st.refresh[l.ID] {
			if p, ok, _ := lookupPinned(cf, l); ok {
				resolved[l.ID], origins[l.ID] = p, OriginCache
				continue
			}
		}
		p, err := fetchAndVerify(ctx, opts.Fetcher, l)
		if err != nil {
			return warnings, err
		}
		if l.Digest == "" {
			warnings = append(warnings, Warning{fmt.Sprintf("Link %q is not pinned", l.ID), fmt.Sprintf("Link %q is not pinned. Fetched version %s with digest %s from %s and recorded it in %s. To pin it explicitly, add digest = %q to the link block in terralink.hcl.",
				l.ID, p.Document.Link.Version, p.Digest, source.Describe(l), cache.FileName, p.Digest)})
		}
		if prev, ok := cf.Links[l.ID]; !ok || prev.Digest != p.Digest || prev.Fingerprint != fp {
			changed = true
		}
		cf.Put(l.ID, source.Describe(l), fp, p)
		resolved[l.ID], origins[l.ID] = p, OriginFetched
	}
	if cf.Prune(keep) {
		changed = true
	}
	if changed {
		if err := cache.Write(cachePath, cf); err != nil {
			warnings = append(warnings, Warning{"Could not write " + cache.FileName, fmt.Sprintf("Could not write %s (%v). This process uses the fetched definitions, but other processes may fetch again; make the directory writable or use %s=readonly with a committed cache.", cachePath, err, EnvCacheMode)})
		}
	}
	return warnings, nil
}

func writeLocked(ctx context.Context, cachePath string, mutate func(*cache.File) *cache.File) error {
	unlock, err := cache.Lock(ctx, cachePath)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := cache.Read(cachePath)
	if err != nil {
		return err
	}
	return cache.Write(cachePath, mutate(cur))
}

func fetchAndVerify(ctx context.Context, f source.Fetcher, l *defs.Link) (*schema.Parsed, error) {
	raw, err := f.Fetch(ctx, l)
	if err != nil {
		return nil, fmt.Errorf("link %q: fetch definitions from %s: %w", l.ID, source.Describe(l), err)
	}
	p, err := schema.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("link %q: definitions from %s are invalid: %w", l.ID, source.Describe(l), err)
	}
	if l.Digest != "" && p.Digest != l.Digest {
		return nil, fmt.Errorf("link %q: definitions from %s have digest %s, but terralink.hcl pins %s. The source changed; review the new version and update the pin to adopt it", l.ID, source.Describe(l), p.Digest, l.Digest)
	}
	if p.Document.Link.ID != l.ID {
		return nil, fmt.Errorf("link %q: definitions from %s describe Link %q; the link block label in terralink.hcl must match the document's link.id", l.ID, source.Describe(l), p.Document.Link.ID)
	}
	return p, nil
}

func linkIDs(ls []*defs.Link) string {
	ids := make([]string, 0, len(ls))
	for _, l := range ls {
		ids = append(ids, fmt.Sprintf("%q", l.ID))
	}
	return strings.Join(ids, ", ")
}

// Prefix returns the Terraform type prefix.
func (s *Snapshot) Prefix() string { return s.prefix }

// ConfigPath returns the terralink.hcl path ("" when none).
func (s *Snapshot) ConfigPath() string { return s.configPath }

// CachePath returns the cache file path ("" when none).
func (s *Snapshot) CachePath() string { return s.cachePath }

// LinkIDs returns the sorted Link ids.
func (s *Snapshot) LinkIDs() []string { return append([]string(nil), s.ids...) }

// Link returns a Link by id.
func (s *Snapshot) Link(id string) (*Link, bool) {
	l, ok := s.links[id]
	return l, ok
}

// Warnings returns non-fatal initialization messages.
// Warning is a non-fatal problem found while building the snapshot.
type Warning struct {
	Summary string
	Detail  string
}

func (w Warning) String() string { return w.Summary + ": " + w.Detail }

// Warnings returns the warnings recorded while building the snapshot.
func (s *Snapshot) Warnings() []Warning { return append([]Warning(nil), s.warnings...) }

// TypeName returns the Terraform type name for a Link type.
func (s *Snapshot) TypeName(linkID, typeID string) string {
	return s.prefix + "_" + linkID + "_" + typeID
}

// ID returns the Link id.
func (l *Link) ID() string { return l.id }

// Name returns the human-readable Link name.
func (l *Link) Name() string { return l.parsed.Document.Link.Name }

// Version returns the Link schema version.
func (l *Link) Version() string { return l.parsed.Document.Link.Version }

// Digest returns the contract digest.
func (l *Link) Digest() string { return l.parsed.Digest }

// Source describes where the definition was loaded from.
func (l *Link) Source() string { return l.source }

// Origin says how the definition was resolved.
func (l *Link) Origin() Origin { return l.origin }

// ResourceTypes returns sorted resource type ids.
func (l *Link) ResourceTypes() []string { return append([]string(nil), l.resources...) }

// DataSourceTypes returns sorted data source type ids.
func (l *Link) DataSourceTypes() []string { return append([]string(nil), l.dataSrcs...) }

// Document returns a deep copy of the definition document.
func (l *Link) Document() *schema.Document { return l.parsed.Document.Clone() }

// Canonical returns a copy of the canonical document bytes.
func (l *Link) Canonical() []byte { return append([]byte(nil), l.parsed.Canonical...) }
