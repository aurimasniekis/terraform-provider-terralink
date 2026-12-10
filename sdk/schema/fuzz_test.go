package schema

import (
	"bytes"
	"os"
	"testing"
)

// FuzzParse feeds untrusted bytes to Parse. It must never panic, and any
// accepted document must round-trip through Pretty with an identical digest.
func FuzzParse(f *testing.F) {
	if b, err := os.ReadFile("testdata/foo.json"); err == nil {
		f.Add(b)
	}
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"format":"terralink.schema/v1","link":{"id":"a","name":"A","version":"0.0.1"},"protocol":{"versions":["1"]},"data_sources":{"x":{"attributes":{"y":{"type":"string","computed":true}}}}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(data)
		if err != nil {
			return
		}
		p2, err := Parse(p.Pretty())
		if err != nil {
			t.Fatalf("pretty output rejected: %v", err)
		}
		if p.Digest != p2.Digest || !bytes.Equal(p.Canonical, p2.Canonical) {
			t.Fatal("digest not stable across pretty round-trip")
		}
	})
}

// FuzzCanonicalJSON checks canonicalization is idempotent.
func FuzzCanonicalJSON(f *testing.F) {
	f.Add([]byte(`{"b":[1,2,{"z":null,"a":"\u0000"}],"a":true}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, d, err := CanonicalJSON(data)
		if err != nil {
			return
		}
		c2, d2, err := CanonicalJSON(c)
		if err != nil || d != d2 || !bytes.Equal(c, c2) {
			t.Fatalf("canonicalization not idempotent: %v", err)
		}
	})
}
