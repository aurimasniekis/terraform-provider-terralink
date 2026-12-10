// Package cache maintains .terralink.cache: a visible, deterministic file
// next to terralink.hcl that records the exact Link definitions a project
// uses. It acts as both cache and lock: a matching entry is used without
// network access, so every provider process (plan, apply, each alias) and
// every machine that checks the file in resolves the same contracts.
//
// The file never contains credentials or timestamps.
package cache

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// FileName is the default cache file name.
const FileName = ".terralink.cache"

// Format identifies the cache file format.
const Format = "terralink.cache/v1"

// MaxFileBytes bounds the cache file size.
const MaxFileBytes = 64 << 20

// ErrCorrupt wraps errors for unreadable cache files.
var ErrCorrupt = errors.New("corrupt .terralink.cache")

// File is the cache file content.
type File struct {
	Format string            `json:"format"`
	Links  map[string]*Entry `json:"links"`
}

// Entry records one resolved Link definition.
type Entry struct {
	// Source is the configured source (query strings removed).
	Source string `json:"source"`
	// Fingerprint identifies the configuration that produced the entry
	// (source URL and digest pin). A changed source or pin is a miss.
	Fingerprint string `json:"fingerprint"`
	// Digest is the contract digest of Document.
	Digest string `json:"digest"`
	// Version is informational (document link.version).
	Version string `json:"version"`
	// Document is the full definition document.
	Document json.RawMessage `json:"document"`
}

// New returns an empty cache.
func New() *File { return &File{Format: Format, Links: map[string]*Entry{}} }

// Fingerprint derives the entry fingerprint from the configured source and
// optional digest pin. Credentials are never part of it.
func Fingerprint(source, pin string) string {
	b, _ := json.Marshal([]string{"terralink.cache.fingerprint/v1", source, pin})
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Read loads the cache file. A missing file yields an empty cache. Any
// other problem returns an error wrapping ErrCorrupt (or an I/O error).
func Read(path string) (*File, error) {
	// Open once and inspect the opened file, so the checks apply to what
	// is actually read (a FIFO or device would block or never end).
	fh, err := os.OpenFile(path, os.O_RDONLY|openFlags, 0)
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrCorrupt, path)
	}
	b, err := io.ReadAll(io.LimitReader(fh, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrCorrupt, path, MaxFileBytes)
	}
	var f File
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, path, err)
	}
	if f.Format != Format {
		return nil, fmt.Errorf("%w: %s: unsupported format %q", ErrCorrupt, path, f.Format)
	}
	if f.Links == nil {
		f.Links = map[string]*Entry{}
	}
	return &f, nil
}

// Lookup returns the parsed document for a Link if the entry exists, its
// fingerprint matches and its document re-validates to the recorded digest.
// A present but invalid entry returns an error describing the problem.
func (f *File) Lookup(id, fingerprint string) (*schema.Parsed, bool, error) {
	e, ok := f.Links[id]
	if !ok || e == nil || e.Fingerprint != fingerprint {
		return nil, false, nil
	}
	p, err := schema.Parse(e.Document)
	if err != nil {
		return nil, false, fmt.Errorf("%w: entry %q: %v", ErrCorrupt, id, err)
	}
	if p.Digest != e.Digest {
		return nil, false, fmt.Errorf("%w: entry %q: document digest %s does not match recorded digest %s", ErrCorrupt, id, p.Digest, e.Digest)
	}
	if p.Document.Link.ID != id {
		return nil, false, fmt.Errorf("%w: entry %q holds a document for Link %q", ErrCorrupt, id, p.Document.Link.ID)
	}
	return p, true, nil
}

// Put records a parsed document.
func (f *File) Put(id, source, fingerprint string, p *schema.Parsed) {
	f.Links[id] = &Entry{
		Source:      source,
		Fingerprint: fingerprint,
		Digest:      p.Digest,
		Version:     p.Document.Link.Version,
		Document:    p.Pretty(),
	}
}

// Prune removes entries whose ids are not in keep. It reports whether
// anything was removed.
func (f *File) Prune(keep map[string]bool) bool {
	changed := false
	for id := range f.Links {
		if !keep[id] {
			delete(f.Links, id)
			changed = true
		}
	}
	return changed
}

// Encode returns the deterministic file content.
func (f *File) Encode() ([]byte, error) {
	ids := make([]string, 0, len(f.Links))
	for id := range f.Links {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	raw, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	return schema.PrettyJSON(raw)
}

// Write atomically replaces the cache file: it writes a temporary file in
// the same directory, syncs it and renames it over the target.
func Write(path string, f *File) error {
	b, err := f.Encode()
	if err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to replace symlink %s", path)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".terralink.cache.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Equal reports whether two caches encode identically.
func Equal(a, b *File) bool {
	ea, err1 := a.Encode()
	eb, err2 := b.Encode()
	return err1 == nil && err2 == nil && bytes.Equal(ea, eb)
}
