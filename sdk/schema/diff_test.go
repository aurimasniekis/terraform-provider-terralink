package schema

import (
	"strings"
	"testing"
)

func diffDoc() *Document {
	d := validDoc()
	d.Resources["widget"].Attributes["size"] = &Attribute{Type: TypeInt64, Optional: true, Computed: true, Default: int64(1),
		Validators: &Validators{Min: i64p(1), Max: i64p(10)}}
	d.Resources["widget"].Attributes["tags"] = &Attribute{Type: TypeMap, Element: &TypeSpec{Type: TypeString}, Optional: true, Sensitive: true}
	d.DataSources = map[string]*DataSource{"widget": {Attributes: map[string]*Attribute{
		"id":   {Type: TypeString, Required: true},
		"name": {Type: TypeString, Computed: true},
	}}}
	return d
}

func i64p(v int64) *int64 { return &v }

func TestDiff(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(d *Document)
		want   []string // "<level> <path>" prefixes; every one must appear
	}{
		{"identical", func(*Document) {}, nil},
		{"version bump only", func(d *Document) { d.Link.Version = "1.1.0" }, nil},
		{"unchanged version", func(d *Document) { d.Resources["widget"].Lifecycle.Async = true },
			[]string{"info resources.widget.lifecycle", "warning link.version"}},
		{"resource removed", func(d *Document) { delete(d.Resources, "widget"); d.Link.Version = "2.0.0" },
			[]string{"breaking resources.widget"}},
		{"breaking without major bump", func(d *Document) { delete(d.Resources, "widget"); d.Link.Version = "1.1.0" },
			[]string{"breaking resources.widget", "breaking link.version"}},
		{"tombstoned", func(d *Document) { d.Resources["widget"].Removed = &Removed{Message: "gone"}; d.Link.Version = "2.0.0" },
			[]string{"breaking resources.widget"}},
		{"type added", func(d *Document) { d.Resources["gadget"] = d.Resources["widget"]; d.Link.Version = "1.1.0" },
			[]string{"info resources.gadget"}},
		{"required attribute added", func(d *Document) {
			d.Resources["widget"].Attributes["owner"] = &Attribute{Type: TypeString, Required: true}
			d.Link.Version = "2.0.0"
		}, []string{"breaking resources.widget.attributes.owner"}},
		{"optional attribute added", func(d *Document) {
			d.Resources["widget"].Attributes["owner"] = &Attribute{Type: TypeString, Optional: true}
			d.Link.Version = "1.1.0"
		}, []string{"info resources.widget.attributes.owner"}},
		{"configurable attribute removed", func(d *Document) { delete(d.Resources["widget"].Attributes, "tags"); d.Link.Version = "2.0.0" },
			[]string{"breaking resources.widget.attributes.tags"}},
		{"computed attribute removed", func(d *Document) { delete(d.Resources["widget"].Attributes, "id"); d.Link.Version = "2.0.0" },
			[]string{"warning resources.widget.attributes.id"}},
		{"identity changed", func(d *Document) {
			d.Resources["widget"].Identity.Attributes = []string{"name"}
			d.Link.Version = "2.0.0"
		},
			[]string{"breaking resources.widget.identity"}},
		{"renamed with migration", func(d *Document) {
			r := d.Resources["widget"]
			r.Attributes["labels"] = r.Attributes["tags"]
			delete(r.Attributes, "tags")
			r.SchemaVersion = 1
			r.Migrations = []Migration{{From: 0, Ops: []MigrationOp{{Rename: &RenameOp{From: "tags", To: "labels"}}}}}
			d.Link.Version = "2.0.0"
		}, []string{"breaking resources.widget.attributes.tags", "info resources.widget.attributes.labels"}},
		{"type changed", func(d *Document) {
			d.Resources["widget"].Attributes["size"].Type = TypeNumber
			d.Link.Version = "2.0.0"
		},
			[]string{"breaking resources.widget.attributes.size"}},
		{"optional to required", func(d *Document) {
			a := d.Resources["widget"].Attributes["tags"]
			a.Optional, a.Required = false, true
			d.Link.Version = "2.0.0"
		}, []string{"breaking resources.widget.attributes.tags"}},
		{"required to optional", func(d *Document) {
			a := d.Resources["widget"].Attributes["name"]
			a.Required, a.Optional = false, true
			d.Link.Version = "1.1.0"
		}, []string{"info resources.widget.attributes.name"}},
		{"default changed", func(d *Document) {
			d.Resources["widget"].Attributes["size"].Default = int64(2)
			d.Link.Version = "1.1.0"
		},
			[]string{"warning resources.widget.attributes.size"}},
		{"validation tightened", func(d *Document) {
			d.Resources["widget"].Attributes["size"].Validators.Max = i64p(5)
			d.Link.Version = "1.1.0"
		},
			[]string{"warning resources.widget.attributes.size.validators"}},
		{"validation loosened", func(d *Document) {
			d.Resources["widget"].Attributes["size"].Validators.Max = i64p(50)
			d.Link.Version = "1.1.0"
		},
			[]string{"info resources.widget.attributes.size.validators"}},
		{"no longer sensitive", func(d *Document) {
			d.Resources["widget"].Attributes["tags"].Sensitive = false
			d.Link.Version = "1.1.0"
		},
			[]string{"warning resources.widget.attributes.tags"}},
		{"replace on change added", func(d *Document) {
			d.Resources["widget"].Attributes["name"].ReplaceOnChange = true
			d.Link.Version = "1.1.0"
		},
			[]string{"warning resources.widget.attributes.name"}},
		{"import dropped", func(d *Document) { d.Resources["widget"].Lifecycle.Import = false; d.Link.Version = "2.0.0" },
			[]string{"breaking resources.widget.lifecycle.import"}},
		{"update dropped", func(d *Document) { d.Resources["widget"].Lifecycle.Update = false; d.Link.Version = "1.1.0" },
			[]string{"warning resources.widget.lifecycle.update"}},
		{"schema version decreased", func(d *Document) { d.Resources["widget"].SchemaVersion = -1; d.Link.Version = "2.0.0" },
			[]string{"breaking resources.widget.schema_version"}},
		{"data source output removed", func(d *Document) {
			delete(d.DataSources["widget"].Attributes, "name")
			d.Link.Version = "1.1.0"
		}, []string{"warning data_sources.widget.attributes.name"}},
		{"data source removed", func(d *Document) { delete(d.DataSources, "widget"); d.Link.Version = "2.0.0" },
			[]string{"breaking data_sources.widget"}},
		{"deprecated", func(d *Document) {
			d.Resources["widget"].Attributes["tags"].Deprecation = &Deprecation{Message: "use labels"}
			d.Link.Version = "1.1.0"
		}, []string{"info resources.widget.attributes.tags"}},
		{"link id changed", func(d *Document) { d.Link.ID = "bar"; d.Link.Version = "2.0.0" }, []string{"breaking link.id"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := diffDoc()
			tc.mutate(n)
			changes := Diff(diffDoc(), n)
			got := make([]string, len(changes))
			for i, c := range changes {
				got[i] = string(c.Level) + " " + c.Path
			}
			if len(tc.want) == 0 && len(changes) > 0 {
				t.Fatalf("unexpected changes: %v", changes)
			}
			for _, w := range tc.want {
				found := false
				for _, g := range got {
					found = found || g == w
				}
				if !found {
					t.Errorf("missing %q in %v", w, changes)
				}
			}
			// Breaking changes are listed first.
			for i := 1; i < len(changes); i++ {
				if rank(changes[i].Level) < rank(changes[i-1].Level) {
					t.Errorf("not sorted by severity: %v", changes)
				}
			}
			if want := strings.Contains(strings.Join(tc.want, " "), "breaking"); want != HasBreaking(changes) {
				t.Errorf("HasBreaking = %v, want %v", !want, want)
			}
		})
	}
}

// A documentation-only change keeps the contract digest (ADR 0013), so it
// needs no version bump.
func TestDiffDocsOnlyNeedsNoVersionBump(t *testing.T) {
	n := diffDoc()
	n.Resources["widget"].Docs.Summary = "x"
	n.Resources["widget"].Attributes["size"].Description = "changed"
	changes := Diff(diffDoc(), n)
	if len(changes) == 0 {
		t.Fatal("documentation changes not reported")
	}
	for _, c := range changes {
		if c.Level != Info {
			t.Errorf("unexpected %s", c)
		}
	}
}
