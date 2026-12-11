package schema

import (
	"slices"
	"strings"
	"testing"
)

func keepPriorDoc() *Document {
	d := validDoc()
	a := d.Resources["widget"].Attributes
	a["tier"] = &Attribute{Type: TypeString, Optional: true, Computed: true, KeepPrior: &KeepPrior{}}
	a["slug"] = &Attribute{Type: TypeString, Computed: true, KeepPrior: &KeepPrior{UnlessChanged: []string{"name"}}}
	a["url"] = &Attribute{Type: TypeString, Computed: true, KeepPrior: &KeepPrior{UnlessChanged: []string{"slug", "tier"}}}
	a["revision"] = &Attribute{Type: TypeInt64, Computed: true}
	d.Resources["widget"].Lifecycle.DetachOnDelete = true
	return d
}

func TestKeepPriorIsValid(t *testing.T) {
	d := keepPriorDoc()
	if err := Validate(d); err != nil {
		t.Fatal(err)
	}
	p, err := Encode(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"keep_prior":{}`, `"keep_prior":{"unless_changed":["name"]}`, `"detach_on_delete":true`} {
		if !strings.Contains(string(p.Canonical), want) {
			t.Errorf("canonical form lacks %s", want)
		}
	}
	got := KeepPriorOrder(d.Resources["widget"].Attributes)
	if slices.Index(got, "url") < slices.Index(got, "slug") || slices.Index(got, "url") < slices.Index(got, "tier") || len(got) != 3 {
		t.Errorf("order = %v, want url after slug and tier", got)
	}
}

func TestKeepPriorOrderWithoutAttributes(t *testing.T) {
	if got := KeepPriorOrder(validDoc().Resources["widget"].Attributes); got == nil || len(got) != 0 {
		t.Errorf("order = %#v, want empty", got)
	}
}

func TestKeepPriorRules(t *testing.T) {
	kp := func(deps ...string) *KeepPrior { return &KeepPrior{UnlessChanged: deps} }
	cases := []struct {
		name   string
		mutate func(d *Document)
		want   string
	}{
		{"data source", func(d *Document) {
			d.DataSources = map[string]*DataSource{"w": {Attributes: map[string]*Attribute{"id": {Type: TypeString, Computed: true, KeepPrior: kp()}}}}
		}, "data_sources.w.attributes.id.keep_prior: is only valid in resources"},
		{"nested", func(d *Document) {
			d.Resources["widget"].Attributes["rules"] = &Attribute{Type: TypeNested, Nesting: NestingList, Optional: true,
				Attributes: map[string]*Attribute{"p": {Type: TypeString, Computed: true, KeepPrior: kp()}}}
		}, "attributes.rules.attributes.p.keep_prior: only top-level"},
		{"not computed", func(d *Document) {
			d.Resources["widget"].Attributes["x"] = &Attribute{Type: TypeString, Optional: true, KeepPrior: kp()}
		}, "attributes.x.keep_prior: requires a computed attribute"},
		{"required", func(d *Document) { d.Resources["widget"].Attributes["name"].KeepPrior = kp() }, "attributes.name.keep_prior: requires a computed"},
		{"stable", func(d *Document) { d.Resources["widget"].Attributes["id"].KeepPrior = kp() }, "attributes.id.keep_prior: is redundant with stable"},
		{"default", func(d *Document) {
			d.Resources["widget"].Attributes["x"] = &Attribute{Type: TypeString, Optional: true, Computed: true, Default: "a", KeepPrior: kp()}
		}, "attributes.x.keep_prior: cannot be combined with a default"},
		{"write-only", func(d *Document) {
			d.Resources["widget"].Attributes["x"] = &Attribute{Type: TypeString, Optional: true, Computed: true, WriteOnly: true, KeepPrior: kp()}
		}, "attributes.x.keep_prior: cannot be combined with write_only"},
		{"unknown dependency", func(d *Document) { d.Resources["widget"].Attributes["slug"].KeepPrior = kp("nope") }, "slug.keep_prior.unless_changed[0]: attribute \"nope\" is not defined"},
		{"self dependency", func(d *Document) { d.Resources["widget"].Attributes["slug"].KeepPrior = kp("slug") }, "slug.keep_prior.unless_changed[0]: an attribute cannot depend on itself"},
		{"duplicate dependency", func(d *Document) { d.Resources["widget"].Attributes["slug"].KeepPrior = kp("name", "name") }, "slug.keep_prior.unless_changed[1]: duplicate attribute"},
		{"write-only dependency", func(d *Document) {
			d.Resources["widget"].Attributes["pw"] = &Attribute{Type: TypeString, Optional: true, WriteOnly: true}
			d.Resources["widget"].Attributes["slug"].KeepPrior = kp("pw")
		}, "slug.keep_prior.unless_changed[0]: attribute \"pw\" is write-only"},
		{"cycle", func(d *Document) {
			d.Resources["widget"].Attributes["slug"].KeepPrior = kp("url")
		}, "widget.attributes: keep_prior unless_changed references form a cycle"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := keepPriorDoc()
			tc.mutate(d)
			err := Validate(d)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

// keep_prior attributes are not identity-eligible: only stable ones are.
func TestKeepPriorIsNotStable(t *testing.T) {
	d := keepPriorDoc()
	d.Resources["widget"].Identity.Attributes = []string{"slug"}
	if err := Validate(d); err != nil {
		t.Fatal(err) // allowed as an identity attribute, like any computed one
	}
	if d.Resources["widget"].Attributes["slug"].Stable {
		t.Fatal("keep_prior must not imply stable")
	}
}

func TestDiffKeepPriorAndDetach(t *testing.T) {
	o, n := diffDoc(), diffDoc()
	n.Resources["widget"].Attributes["tags"].Computed = true
	n.Resources["widget"].Attributes["tags"].KeepPrior = &KeepPrior{}
	n.Resources["widget"].Lifecycle.DetachOnDelete = true
	n.Link.Version = "1.1.0"
	got := map[string]Level{}
	for _, c := range Diff(o, n) {
		got[c.Path] = c.Level
	}
	if got["resources.widget.attributes.tags.keep_prior"] != Info {
		t.Errorf("keep_prior: %v", got)
	}
	if got["resources.widget.lifecycle.detach_on_delete"] != Warning {
		t.Errorf("detach_on_delete: %v", got)
	}
	if _, ok := got["resources.widget.lifecycle"]; ok {
		t.Errorf("detach_on_delete also reported as a recovery setting: %v", got)
	}
	back := Diff(n, o)
	found := false
	for _, c := range back {
		found = found || (c.Path == "resources.widget.lifecycle.detach_on_delete" && c.Level == Warning)
	}
	if !found {
		t.Errorf("removing detach_on_delete not a warning: %v", back)
	}
}
