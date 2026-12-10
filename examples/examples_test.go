// Package examples holds cross-example checks.
package examples

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/examples/platform-link/platformlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/docgen"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func compiled(t *testing.T) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.JSONSchema()))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("terralink.schema.v1.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("terralink.schema.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func instance(t *testing.T, raw []byte) any {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The published JSON Schema accepts every document the SDK produces.
func TestExampleDocumentsMatchJSONSchema(t *testing.T) {
	s := compiled(t)
	foo, _ := foolink.New(foolink.NewStore())
	platform, _ := platformlink.New(platformlink.NewStore())
	for _, f := range []*link.Frozen{foo, platform} {
		if err := s.Validate(instance(t, f.Pretty())); err != nil {
			t.Errorf("%s: %v", f.ID(), err)
		}
	}
	for _, p := range []string{"foo-link/schemas/foo.schema.json", "platform-link/schemas/platform.schema.json"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(instance(t, b)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestJSONSchemaRejectsStructuralErrors(t *testing.T) {
	s := compiled(t)
	foo, _ := foolink.New(foolink.NewStore())
	mutate := func(f func(m map[string]any)) []byte {
		var m map[string]any
		_ = json.Unmarshal(foo.Pretty(), &m)
		f(m)
		b, _ := json.Marshal(m)
		return b
	}
	widget := func(m map[string]any) map[string]any {
		return m["resources"].(map[string]any)["widget"].(map[string]any)
	}
	cases := map[string][]byte{
		"unknown top-level field": mutate(func(m map[string]any) { m["extra"] = true }),
		"bad link id":             mutate(func(m map[string]any) { m["link"].(map[string]any)["id"] = "Foo_Bar" }),
		"unknown attribute type":  mutate(func(m map[string]any) { widget(m)["attributes"].(map[string]any)["x"] = map[string]any{"type": "uuid"} }),
		"list without element":    mutate(func(m map[string]any) { widget(m)["attributes"].(map[string]any)["x"] = map[string]any{"type": "list"} }),
		"two ops in one": mutate(func(m map[string]any) {
			widget(m)["migrations"] = []any{map[string]any{"from": 0, "ops": []any{map[string]any{"drop": map[string]any{"attribute": "a"}, "rename": map[string]any{"from": "a", "to": "b"}}}}}
		}),
		"wrong format": mutate(func(m map[string]any) { m["format"] = "terralink.schema/v2" }),
	}
	for name, doc := range cases {
		if err := s.Validate(instance(t, doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// docs/public serves copies of the JSON Schema and canonical vectors;
// they must not drift.
func TestPublishedCopies(t *testing.T) {
	for _, pair := range [][2]string{
		{"../docs/public/schemas/canonical-vectors.json", "../sdk/schema/testdata/canonical-vectors.json"},
		{"../docs/public/schemas/terralink.openapi.v1.json", "../sdk/protocol/openapi.v1.json"},
	} {
		a, err1 := os.ReadFile(pair[0])
		b, err2 := os.ReadFile(pair[1])
		if err1 != nil || err2 != nil || !bytes.Equal(a, b) {
			t.Errorf("%s differs from %s; copy it", pair[0], pair[1])
		}
	}
}

func TestPublishedJSONSchemaCopy(t *testing.T) {
	b, err := os.ReadFile("../docs/public/schemas/terralink.schema.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, schema.JSONSchema()) {
		t.Fatal("docs/public/schemas/terralink.schema.v1.json differs from sdk/schema/terralink.schema.v1.json; copy it")
	}
	if !strings.Contains(string(b), `"$id"`) {
		t.Fatal("missing $id")
	}
}

// The reference pages on the docs site are generated from the example
// definitions and must not drift from them.
func TestGeneratedReferencePagesAreCurrent(t *testing.T) {
	for _, l := range []string{"foo", "platform"} {
		raw, err := os.ReadFile(filepath.Join(l+"-link", "schemas", l+".schema.json"))
		if err != nil {
			t.Fatal(err)
		}
		p, err := schema.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		pages, err := docgen.Render(p, docgen.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, pg := range pages {
			path := filepath.Join("..", "docs", "links", l, filepath.FromSlash(pg.Path))
			cur, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(cur, pg.Content) {
				t.Errorf("%s is out of date: run go run ./cmd/terralink docs --out docs/links/%s examples/%s-link/schemas/%s.schema.json", path, l, l, l)
			}
		}
	}
}
