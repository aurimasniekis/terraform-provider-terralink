package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Parsed is a validated document together with its canonical bytes and
// contract digest.
type Parsed struct {
	Document  *Document
	Canonical []byte
	Digest    string
}

// Parse decodes, canonicalizes and validates an untrusted schema document.
//
// Unknown fields are rejected so that a document can never carry semantics
// this version of TerraLink would silently ignore.
func Parse(data []byte) (*Parsed, error) {
	canonical, digest, err := CanonicalJSON(data)
	if err != nil {
		return nil, fmt.Errorf("parse schema document: %w", err)
	}
	var doc Document
	dec := json.NewDecoder(bytes.NewReader(canonical))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse schema document: %w", err)
	}
	if err := Validate(&doc); err != nil {
		return nil, err
	}
	return &Parsed{Document: &doc, Canonical: canonical, Digest: digest}, nil
}

// Encode returns the canonical bytes and digest of a Go-constructed document
// after validating it. Encoding the result with Parse yields the same digest.
func Encode(doc *Document) (*Parsed, error) {
	if doc == nil {
		return nil, fmt.Errorf("encode schema document: nil document")
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode schema document: %w", err)
	}
	return Parse(raw)
}

// Pretty returns the deterministic, human-readable export form of a parsed
// document (sorted keys, two-space indentation, trailing newline).
func (p *Parsed) Pretty() []byte {
	out, err := PrettyJSON(p.Canonical)
	if err != nil {
		// Canonical bytes were produced by this package and always re-parse.
		panic(fmt.Sprintf("terralink/schema: canonical bytes failed to re-parse: %v", err))
	}
	return out
}

// Clone returns a deep copy of the document.
func (d *Document) Clone() *Document {
	raw, err := json.Marshal(d)
	if err != nil {
		panic(fmt.Sprintf("terralink/schema: clone marshal: %v", err))
	}
	var out Document
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		panic(fmt.Sprintf("terralink/schema: clone unmarshal: %v", err))
	}
	return &out
}
