package docgen_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/docgen"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func parse(t *testing.T, d *schema.Document) *schema.Parsed {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	p, err := schema.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func doc() *schema.Document {
	return &schema.Document{
		Format:   schema.FormatV1,
		Link:     schema.LinkInfo{ID: "acme", Name: "Acme <b>Link</b>", Version: "1.0.0", Summary: "Hello {{ evil }}"},
		Protocol: schema.ProtocolInfo{Versions: []string{"1"}},
		Resources: map[string]*schema.Resource{
			"thing": {
				Docs: schema.Docs{
					Summary:  "A thing.",
					Examples: []schema.Example{{HCL: "provider \"tl\" {}\nresource \"tl_acme_thing\" \"x\" {\n  provider = tl.eu\n  note = \"```\"\n}\nresource \"tl_other_thing\" \"y\" {}"}},
				},
				Identity:  schema.Identity{Attributes: []string{"id"}},
				Lifecycle: schema.Lifecycle{Update: true, Import: true, NaturalKey: []string{"name"}},
				Attributes: map[string]*schema.Attribute{
					"id":     {Type: schema.TypeString, Computed: true, Stable: true},
					"name":   {Type: schema.TypeString, Required: true, ReplaceOnChange: true, Description: "Name <script>"},
					"secret": {Type: schema.TypeString, Optional: true, Sensitive: true, WriteOnly: true},
					"spec": {Type: schema.TypeNested, Nesting: schema.NestingList, Optional: true, Attributes: map[string]*schema.Attribute{
						"key": {Type: schema.TypeString, Required: true},
					}},
				},
			},
			"old": {Removed: &schema.Removed{Message: "Use thing."}, Identity: schema.Identity{Attributes: []string{"id"}},
				Attributes: map[string]*schema.Attribute{"id": {Type: schema.TypeString, Computed: true}}},
		},
	}
}

func render(t *testing.T, prefix string) map[string]string {
	t.Helper()
	pages, err := docgen.Render(parse(t, doc()), docgen.Options{Prefix: prefix})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, p := range pages {
		out[p.Path] = string(p.Content)
	}
	return out
}

func TestPagesAndEscaping(t *testing.T) {
	pages := render(t, "")
	if len(pages) != 2 || pages["index.md"] == "" || pages["resources/thing.md"] == "" {
		t.Fatalf("pages: %v", keys(pages))
	}
	index, thing := pages["index.md"], pages["resources/thing.md"]
	for _, bad := range []string{"<b>", "{{", "<script>"} {
		if strings.Contains(index+thing, bad) {
			t.Errorf("unescaped %q in output", bad)
		}
	}
	for _, want := range []string{"## Removed resources", "`tl_acme_old`: Use thing.", "[`tl_acme_thing`](resources/thing.md): A thing."} {
		if !strings.Contains(index, want) {
			t.Errorf("index lacks %q", want)
		}
	}
	for _, want := range []string{
		"# tl_acme_thing (Resource)",
		"- `name` (String) Name &lt;script&gt;. Changing this forces a new object.",
		"Write-only: sent to the service but never stored",
		"(Attributes List) (see [below for nested schema](#nested-spec))",
		`<a id="nested-spec"></a>`,
		"#### Required\n\n- `key` (String)",
		"natural key (`name`)",
		"import by resource identity",
		"- `terralink_contract` (String)",
		"````hcl\n", // fence longer than the ``` inside the example
	} {
		if !strings.Contains(thing, want) {
			t.Errorf("resource page lacks %q", want)
		}
	}
	for _, line := range strings.Split(thing, "\n") {
		if strings.HasPrefix(line, "- `secret`") && (strings.Contains(line, "forces a new object") || strings.Contains(line, "stored in state.")) {
			t.Errorf("write-only attribute documented as stored or replacing: %s", line)
		}
	}
}

func TestPrefixRewrite(t *testing.T) {
	thing := render(t, "tl")["resources/thing.md"]
	for _, want := range []string{"# tl_acme_thing (Resource)", `resource "tl_acme_thing" "x"`, "provider = tl.eu", `provider "tl" {}`, `resource "tl_other_thing"`} {
		if !strings.Contains(thing, want) {
			t.Errorf("lacks %q", want)
		}
	}
	if _, err := docgen.Render(parse(t, doc()), docgen.Options{Prefix: "Bad_Prefix"}); err == nil {
		t.Error("invalid prefix accepted")
	}
}

// Identity is documented only when the provider would advertise it.
func TestIdentityDocumentedOnlyWhenImmutable(t *testing.T) {
	d := doc()
	d.Resources["thing"].Attributes["id"] = &schema.Attribute{Type: schema.TypeString, Computed: true}
	pages, err := docgen.Render(parse(t, d), docgen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if p.Path == "resources/thing.md" && strings.Contains(string(p.Content), "identity") {
			t.Error("identity documented for a non-stable id")
		}
	}
}

func TestKeepPriorAndDetachDocumented(t *testing.T) {
	d := doc()
	r := d.Resources["thing"]
	r.Lifecycle.DetachOnDelete = true
	r.Attributes["tier"] = &schema.Attribute{Type: schema.TypeString, Optional: true, Computed: true, KeepPrior: &schema.KeepPrior{}}
	r.Attributes["slug"] = &schema.Attribute{Type: schema.TypeString, Computed: true, KeepPrior: &schema.KeepPrior{UnlessChanged: []string{"name"}}}
	pages, err := docgen.Render(parse(t, d), docgen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var page string
	for _, p := range pages {
		if p.Path == "resources/thing.md" {
			page = string(p.Content)
		}
	}
	for _, want := range []string{
		"Keeps its previous value unless configured.",
		"Keeps its previous value when the resource changes; it is recomputed when `name` changes.",
		"Destroying this resource only detaches it",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q:\n%s", want, page)
		}
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
