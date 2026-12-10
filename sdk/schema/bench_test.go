package schema

import (
	"encoding/json"
	"fmt"
	"testing"
)

// LargeDocument builds a definition with n resources of m attributes each,
// including nested attributes, for benchmarks.
func largeDocument(n, m int) []byte {
	d := &Document{Format: FormatV1, Link: LinkInfo{ID: "big", Name: "Big Link", Version: "1.0.0"}, Protocol: ProtocolInfo{Versions: []string{"1"}},
		Resources: map[string]*Resource{}}
	for i := range n {
		attrs := map[string]*Attribute{"id": {Type: TypeString, Computed: true, Stable: true, Description: "Identifier."}}
		for j := range m {
			attrs[fmt.Sprintf("attr_%d", j)] = &Attribute{Type: TypeString, Optional: true, Description: "An attribute with some documentation text."}
		}
		attrs["nested"] = &Attribute{Type: TypeNested, Nesting: NestingList, Optional: true, Attributes: map[string]*Attribute{
			"key": {Type: TypeString, Required: true}, "value": {Type: TypeInt64, Optional: true},
		}}
		d.Resources[fmt.Sprintf("type_%d", i)] = &Resource{Identity: Identity{Attributes: []string{"id"}}, Lifecycle: Lifecycle{Update: true, Import: true}, Attributes: attrs}
	}
	b, _ := json.Marshal(d)
	return b
}

func BenchmarkParse(b *testing.B) {
	for _, size := range []struct{ n, m int }{{1, 10}, {50, 30}, {200, 50}} {
		doc := largeDocument(size.n, size.m)
		b.Run(fmt.Sprintf("%dx%d/%dKiB", size.n, size.m, len(doc)>>10), func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Parse(doc); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
