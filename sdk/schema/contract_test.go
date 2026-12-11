package schema

import "testing"

// Every documentation member is outside the contract (ADR 0013); every
// other change is inside it.
func TestDigestIgnoresDocumentation(t *testing.T) {
	base := mustEncode(t, diffDoc()).Digest

	d := diffDoc()
	d.Link.Name = "Renamed"
	d.Link.Summary, d.Link.DescriptionMD = "s", "md"
	w := d.Resources["widget"]
	w.Docs = Docs{Summary: "s", DescriptionMD: "md", Category: "c", Examples: []Example{{HCL: "x"}}, Notes: []Note{{Kind: "note", MD: "n"}}, SeeAlso: []string{"https://example.com"}}
	w.Deprecation = &Deprecation{Message: "m", Since: "1.0.0"}
	w.Identity.ImportIDDescription = "the id"
	for _, a := range w.Attributes {
		a.Description, a.DescriptionMD, a.Example = "d", "md", "e"
		a.Deprecation = &Deprecation{Message: "old"}
	}
	d.DataSources["widget"].Docs.Summary = "lookup"
	d.DataSources["widget"].Deprecation = &Deprecation{Message: "old"}
	d.DataSources["widget"].Attributes["name"].Description = "n"
	if got := mustEncode(t, d).Digest; got != base {
		t.Fatalf("documentation changed the digest: %s != %s", got, base)
	}

	for name, mutate := range map[string]func(*Document){
		"version": func(d *Document) { d.Link.Version = "9.9.9" },
		// These steer which endpoint and credential flow users configure.
		"homepage":     func(d *Document) { d.Link.Homepage = "https://example.com" },
		"support":      func(d *Document) { d.Link.Support = &Support{URL: "https://example.com/help"} },
		"auth notes":   func(d *Document) { d.Link.AuthNotesMD = "auth" },
		"runtime hint": func(d *Document) { d.Link.RuntimeHint = "https://api.example.com" },
		"flag":         func(d *Document) { d.Resources["widget"].Attributes["tags"].Sensitive = false },
		"validator":    func(d *Document) { d.Resources["widget"].Attributes["size"].Validators.Max = i64p(11) },
		"lifecycle":    func(d *Document) { d.Resources["widget"].Lifecycle.Async = true },
		"removed":      func(d *Document) { d.Resources["widget"].Removed = &Removed{Message: "gone"} },
	} {
		d := diffDoc()
		mutate(d)
		if mustEncode(t, d).Digest == base {
			t.Errorf("%s: contract change kept the digest", name)
		}
	}
}

func TestRemovedMessageIsDocumentation(t *testing.T) {
	a, b := diffDoc(), diffDoc()
	a.Resources["widget"].Removed = &Removed{Message: "gone"}
	b.Resources["widget"].Removed = &Removed{Message: "use gadget", Since: "2.0.0"}
	if mustEncode(t, a).Digest != mustEncode(t, b).Digest {
		t.Fatal("removed.message changed the digest")
	}
}

func mustEncode(t *testing.T, d *Document) *Parsed {
	t.Helper()
	p, err := Encode(d)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
