package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func contractAttrs() map[string]*schema.Attribute {
	str := &schema.TypeSpec{Type: schema.TypeString}
	return map[string]*schema.Attribute{
		"secret": {Type: schema.TypeString, Optional: true, Sensitive: true},
		"tags":   {Type: schema.TypeMap, Element: str, Optional: true},
		"names":  {Type: schema.TypeSet, Element: str, Optional: true},
		"rules": {Type: schema.TypeNested, Nesting: schema.NestingList, Optional: true, Attributes: map[string]*schema.Attribute{
			"priority": {Type: schema.TypeString, Optional: true},
			"token":    {Type: schema.TypeString, Optional: true, Sensitive: true},
		}},
		"grants": {Type: schema.TypeNested, Nesting: schema.NestingSet, Optional: true, Attributes: map[string]*schema.Attribute{
			"name": {Type: schema.TypeString, Required: true},
			"key":  {Type: schema.TypeString, Optional: true, Sensitive: true},
		}},
		"opts": {Type: schema.TypeNested, Nesting: schema.NestingSingle, Optional: true, Attributes: map[string]*schema.Attribute{
			"mode": {Type: schema.TypeString, Optional: true},
		}},
	}
}

func TestPointerToPathNested(t *testing.T) {
	attrs := contractAttrs()
	cases := map[string]struct {
		ptr    string
		want   path.Path
		redact bool
	}{
		"top level":     {"/secret", path.Root("secret"), true},
		"list nested":   {"/rules/0/priority", path.Root("rules").AtListIndex(0).AtName("priority"), false},
		"sensitive sub": {"/rules/1/token", path.Root("rules").AtListIndex(1).AtName("token"), true},
		"map key":       {"/tags/a~1b", path.Root("tags").AtMapKey("a/b"), false},
		"set element":   {"/names/3", path.Root("names"), false},
		"single nested": {"/opts/mode", path.Root("opts").AtName("mode"), false},
	}
	for name, c := range cases {
		got, ok, redact := walkPointer(path.Empty(), attrs, c.ptr)
		if !ok || !got.Equal(c.want) || redact != c.redact {
			t.Errorf("%s: got %s ok=%v redact=%v, want %s redact=%v", name, got, ok, redact, c.want, c.redact)
		}
	}
	if _, ok := pointerToPath(path.Empty(), attrs, ""); ok {
		t.Error("empty pointer must not resolve to an attribute")
	}
}

func TestInconsistencyShowsNestedValuesAndRedacts(t *testing.T) {
	attrs := contractAttrs()
	rule := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"priority": tftypes.String, "token": tftypes.String}}
	obj := func(priority, token any) tftypes.Value {
		return tftypes.NewValue(rule, map[string]tftypes.Value{
			"priority": tftypes.NewValue(tftypes.String, priority),
			"token":    tftypes.NewValue(tftypes.String, token),
		})
	}
	list := func(o tftypes.Value) tftypes.Value {
		return tftypes.NewValue(tftypes.List{ElementType: rule}, []tftypes.Value{o})
	}

	err := checkConsistent(list(obj(nil, nil)), list(obj("high", nil)), "/rules")
	inc, ok := err.(*inconsistency)
	if !ok || inc.Pointer != "/rules/0/priority" {
		t.Fatalf("got %v", err)
	}
	if got := inc.describe(attrs); got != `planned null, returned "high"` {
		t.Errorf("describe = %q", got)
	}

	err = checkConsistent(list(obj(nil, "old-secret")), list(obj(nil, "new-secret")), "/rules")
	inc, _ = err.(*inconsistency)
	got := inc.describe(attrs)
	if inc.Pointer != "/rules/0/token" || got != "planned (sensitive value), returned (sensitive value)" || strings.Contains(got, "secret") {
		t.Errorf("pointer %q describe %q", inc.Pointer, got)
	}
}

func TestCollectionDifferenceNeverPrintsNestedSensitiveValues(t *testing.T) {
	const canary = "canary-nested-5b2e"
	attrs := contractAttrs()
	rule := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"priority": tftypes.String, "token": tftypes.String}}
	obj := func(priority, token string) tftypes.Value {
		return tftypes.NewValue(rule, map[string]tftypes.Value{
			"priority": tftypes.NewValue(tftypes.String, priority),
			"token":    tftypes.NewValue(tftypes.String, token),
		})
	}
	list := func(o ...tftypes.Value) tftypes.Value {
		return tftypes.NewValue(tftypes.List{ElementType: rule}, o)
	}
	// The result drops rules[1]; the whole list is printed.
	err := checkConsistent(list(obj("low", canary), obj("low", "x")), list(obj("low", canary)), "/rules")
	inc, ok := err.(*inconsistency)
	if !ok || inc.Pointer != "/rules" {
		t.Fatalf("got %v", err)
	}
	got := inc.describe(attrs)
	if strings.Contains(got, canary) || !strings.Contains(got, sensitivePlaceholder) || !strings.Contains(got, `"priority":"low"`) {
		t.Errorf("describe = %q", got)
	}

	// A nested set differs.
	grant := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"name": tftypes.String, "key": tftypes.String}}
	set := func(key string) tftypes.Value {
		return tftypes.NewValue(tftypes.Set{ElementType: grant}, []tftypes.Value{tftypes.NewValue(grant, map[string]tftypes.Value{
			"name": tftypes.NewValue(tftypes.String, "g"), "key": tftypes.NewValue(tftypes.String, key)})})
	}
	err = checkConsistent(set(canary), set(canary+"-other"), "/grants")
	inc, ok = err.(*inconsistency)
	if !ok {
		t.Fatalf("got %v", err)
	}
	got = inc.describe(attrs)
	if strings.Contains(got, canary) || !strings.Contains(got, sensitivePlaceholder) {
		t.Errorf("describe = %q", got)
	}

	// A detail received from another gateway is sanitized too.
	for _, c := range []struct{ ptr, detail string }{
		{"/rules", `planned [{"token":"` + canary + `"}], returned []`},
		{"/rules/0/token", "planned " + canary + ", returned null"},
		{"/grants", `planned [{"key":"` + canary + `"}], returned []`},
	} {
		if out := redactViolationDetail(attrs, c.ptr, c.detail); strings.Contains(out, canary) {
			t.Errorf("%s: %q", c.ptr, out)
		}
	}
	if out := redactViolationDetail(attrs, "/tags/a", `planned "1", returned "2"`); out != `planned "1", returned "2"` {
		t.Errorf("plain detail changed: %q", out)
	}
}
