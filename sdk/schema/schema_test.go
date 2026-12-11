package schema

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseValidDocument(t *testing.T) {
	p, err := Parse(mustRead(t, "testdata/foo.json"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if p.Document.Link.ID != "foo" || p.Document.Resources["widget"] == nil {
		t.Fatalf("unexpected document: %+v", p.Document.Link)
	}
	if !strings.HasPrefix(p.Digest, DigestPrefix) || len(p.Digest) != len(DigestPrefix)+64 {
		t.Fatalf("bad digest %q", p.Digest)
	}
}

// The digest must not depend on key order, whitespace or escaping choices.
func TestDigestIsFormattingIndependent(t *testing.T) {
	orig := mustRead(t, "testdata/foo.json")
	p1, err := Parse(orig)
	if err != nil {
		t.Fatal(err)
	}
	pretty := p1.Pretty()
	p2, err := Parse(pretty)
	if err != nil {
		t.Fatal(err)
	}
	p3, err := Parse(p1.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	if p1.Digest != p2.Digest || p1.Digest != p3.Digest {
		t.Fatalf("digests differ: %s %s %s", p1.Digest, p2.Digest, p3.Digest)
	}
	if !bytes.Equal(pretty, p2.Pretty()) {
		t.Fatal("pretty output is not a fixed point")
	}
	// Go-constructed documents encode to the same digest.
	p4, err := Encode(p1.Document)
	if err != nil {
		t.Fatal(err)
	}
	if p4.Digest != p1.Digest {
		t.Fatalf("Encode digest %s != Parse digest %s", p4.Digest, p1.Digest)
	}
}

func TestCanonicalJSONVectors(t *testing.T) {
	cases := map[string]string{
		`{"b":1,"a":[true,false,null],"c":"x"}`:    `{"a":[true,false,null],"b":1,"c":"x"}`,
		`{ "s": "é\u0001\n<>&\"\\/" }`:             "{\"s\":\"é\\u0001\\n<>&\\\"\\\\/\"}",
		`{"😀":1,"":2}`:                            "{\"\U0001F600\":1,\"\":2}", // UTF-16 ordering: D83D < E000
		`[-9007199254740991, 0, 9007199254740991]`: `[-9007199254740991,0,9007199254740991]`,
	}
	for in, want := range cases {
		got, _, err := CanonicalJSON([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if string(got) != want {
			t.Errorf("CanonicalJSON(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestCanonicalJSONRejects(t *testing.T) {
	cases := map[string]string{
		`{"a":1,"a":2}`:          "duplicate",
		`{"a":1.5}`:              "not an integer",
		`{"a":9007199254740992}`: "not an integer",
		`{"a":1} {}`:             "unexpected data",
		"\"\xff\"":               "UTF-8",
		strings.Repeat("[", MaxJSONDepth+2) + strings.Repeat("]", MaxJSONDepth+2): "nesting",
	}
	for in, want := range cases {
		_, _, err := CanonicalJSON([]byte(in))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CanonicalJSON(%.40q) error = %v, want containing %q", in, err, want)
		}
	}
	big := bytes.Repeat([]byte(" "), MaxDocumentBytes+1)
	if _, _, err := CanonicalJSON(big); err == nil {
		t.Error("oversized document accepted")
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	doc := strings.Replace(string(mustRead(t, "testdata/foo.json")), `"format"`, `"surprise": true, "format"`, 1)
	if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "surprise") {
		t.Fatalf("expected unknown field error, got %v", err)
	} else {
		var uf *UnsupportedFeatureError
		if !errors.As(err, &uf) || !strings.Contains(err.Error(), "Upgrade the TerraLink provider (or the terralink CLI)") {
			t.Fatalf("missing upgrade hint: %v", err)
		}
	}
	// Other parse failures carry no upgrade hint.
	if _, err := Parse([]byte(`{"format":`)); err == nil || strings.Contains(err.Error(), "Upgrade") {
		t.Fatalf("unexpected hint on a syntax error: %v", err)
	}
}

func validDoc() *Document {
	return &Document{
		Format:   FormatV1,
		Link:     LinkInfo{ID: "foo", Name: "Foo Link", Version: "1.0.0"},
		Protocol: ProtocolInfo{Versions: []string{"1"}},
		Resources: map[string]*Resource{
			"widget": {
				Identity:  Identity{Attributes: []string{"id"}},
				Lifecycle: Lifecycle{Update: true, Import: true},
				Attributes: map[string]*Attribute{
					"id":   {Type: TypeString, Computed: true, Stable: true},
					"name": {Type: TypeString, Required: true},
				},
			},
		},
	}
}

func TestWriteOnlyIsValid(t *testing.T) {
	d := validDoc()
	d.Resources["widget"].Attributes["password_wo"] = &Attribute{Type: TypeString, Optional: true, Sensitive: true, WriteOnly: true}
	d.Resources["widget"].Attributes["password_version"] = &Attribute{Type: TypeInt64, Optional: true}
	if err := Validate(d); err != nil {
		t.Fatal(err)
	}
}

func TestValidateReportsAllProblems(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(d *Document)
		want   []string
	}{
		{"bad link id", func(d *Document) { d.Link.ID = "foo_bar" }, []string{"link.id"}},
		{"bad version", func(d *Document) { d.Link.Version = "v1" }, []string{"link.version"}},
		{"bad format", func(d *Document) { d.Format = "x" }, []string{"format"}},
		{"no protocol", func(d *Document) { d.Protocol.Versions = nil }, []string{"protocol.versions"}},
		{"reserved attr", func(d *Document) {
			d.Resources["widget"].Attributes["terralink_contract"] = &Attribute{Type: TypeString, Computed: true}
			d.Resources["widget"].Attributes["count"] = &Attribute{Type: TypeInt64, Optional: true}
		}, []string{"attributes.terralink_contract", "attributes.count"}},
		{"required+computed", func(d *Document) {
			d.Resources["widget"].Attributes["name"].Computed = true
		}, []string{"required attributes cannot"}},
		{"default without computed", func(d *Document) {
			d.Resources["widget"].Attributes["x"] = &Attribute{Type: TypeString, Optional: true, Default: "a"}
		}, []string{"attributes.x.default"}},
		{"default wrong type", func(d *Document) {
			d.Resources["widget"].Attributes["x"] = &Attribute{Type: TypeBool, Optional: true, Computed: true, Default: "a"}
		}, []string{"expected a bool"}},
		{"identity missing", func(d *Document) { d.Resources["widget"].Identity.Attributes = []string{"nope"} }, []string{"identity.attributes[0]"}},
		{"bad lifecycle references", func(d *Document) {
			lc := &d.Resources["widget"].Lifecycle
			lc.ReadAfterWrite, lc.NaturalKey = "1h", []string{"nope"}
		}, []string{"lifecycle.read_after_write", "lifecycle.natural_key[0]"}},
		{"write-only computed", func(d *Document) {
			d.Resources["widget"].Attributes["secret"] = &Attribute{Type: TypeString, Optional: true, Computed: true, WriteOnly: true}
		}, []string{"attributes.secret.write_only"}},
		{"write-only misuse", func(d *Document) {
			r := d.Resources["widget"]
			r.Attributes["a"] = &Attribute{Type: TypeString, Optional: true, WriteOnly: true, Default: "x"}
			r.Attributes["b"] = &Attribute{Type: TypeString, Optional: true, WriteOnly: true, ReplaceOnChange: true}
			r.Attributes["c"] = &Attribute{Type: TypeSet, Element: &TypeSpec{Type: TypeString}, Optional: true, WriteOnly: true}
			r.Attributes["name"].WriteOnly = true
			r.Lifecycle.NaturalKey = []string{"name"}
			d.DataSources = map[string]*DataSource{"w": {Attributes: map[string]*Attribute{
				"q": {Type: TypeString, Optional: true, WriteOnly: true}, "id": {Type: TypeString, Computed: true}}}}
		}, []string{"attributes.a.write_only", "attributes.b.write_only", "attributes.c.write_only", "lifecycle.natural_key[0]", "data_sources.w.attributes.q.write_only"}},
		{"list without element", func(d *Document) {
			d.Resources["widget"].Attributes["tags"] = &Attribute{Type: TypeList, Optional: true}
		}, []string{"attributes.tags.element"}},
		{"bad pattern", func(d *Document) {
			d.Resources["widget"].Attributes["name"].Validators = &Validators{Pattern: "("}
		}, []string{"pattern"}},
		{"validator on wrong type", func(d *Document) {
			one := int64(1)
			d.Resources["widget"].Attributes["name"].Validators = &Validators{Min: &one}
		}, []string{"min and max only apply"}},
		{"replace on computed", func(d *Document) {
			d.Resources["widget"].Attributes["id"].ReplaceOnChange = true
		}, []string{"replace_on_change"}},
		{"migration out of range", func(d *Document) {
			d.Resources["widget"].Migrations = []Migration{{From: 0, Ops: []MigrationOp{{Drop: &DropOp{Attribute: "x"}}}}}
		}, []string{"migrations[0].from"}},
		{"nested depth", func(d *Document) {
			a := &Attribute{Type: TypeString, Optional: true}
			for i := 0; i < MaxAttributeDepth+1; i++ {
				a = &Attribute{Type: TypeNested, Nesting: NestingSingle, Optional: true, Attributes: map[string]*Attribute{"n": a}}
			}
			d.Resources["widget"].Attributes["deep"] = a
		}, []string{"deeper than"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := validDoc()
			tc.mutate(d)
			err := Validate(d)
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("expected ValidationError, got %v", err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
	if err := Validate(validDoc()); err != nil {
		t.Fatalf("valid document rejected: %v", err)
	}
}

func TestCloneIsDeep(t *testing.T) {
	d := validDoc()
	c := d.Clone()
	c.Resources["widget"].Attributes["name"].Description = "changed"
	if d.Resources["widget"].Attributes["name"].Description != "" {
		t.Fatal("Clone shares attribute pointers")
	}
}
