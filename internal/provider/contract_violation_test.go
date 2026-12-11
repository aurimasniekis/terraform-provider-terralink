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
		"smap":   {Type: schema.TypeMap, Element: str, Optional: true, Sensitive: true},
		"nset": {Type: schema.TypeNested, Nesting: schema.NestingSet, Optional: true, Attributes: map[string]*schema.Attribute{
			"token": {Type: schema.TypeString, Optional: true, Sensitive: true},
		}},
		"names": {Type: schema.TypeSet, Element: str, Optional: true},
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

func TestSensitiveMapKeysNeverReachThePointer(t *testing.T) {
	const canary = "canary-key-9f3a"
	attrs := contractAttrs()
	m := func(kv ...string) tftypes.Value {
		vals := map[string]tftypes.Value{}
		for i := 0; i < len(kv); i += 2 {
			vals[kv[i]] = tftypes.NewValue(tftypes.String, kv[i+1])
		}
		return tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, vals)
	}
	for name, c := range map[string]struct{ planned, returned tftypes.Value }{
		"added":   {m("a", "1"), m("a", "1", canary, "2")},
		"dropped": {m("a", "1", canary, "2"), m("a", "1")},
		"value":   {m(canary, "1"), m(canary, "2")},
	} {
		err := checkConsistent(c.planned, c.returned, "/smap")
		inc, ok := err.(*inconsistency)
		if !ok {
			t.Fatalf("%s: got %v", name, err)
		}
		if got := inc.safePointer(attrs); got != "/smap" {
			t.Errorf("%s: safe pointer %q", name, got)
		}
		if got := inc.describe(attrs); strings.Contains(got, canary) {
			t.Errorf("%s: describe %q", name, got)
		}
	}
	// The path also stops at the sensitive attribute.
	if p, ok, redact := walkPointer(path.Empty(), attrs, "/smap/"+canary); !ok || !redact || !p.Equal(path.Root("smap")) {
		t.Errorf("path %s ok=%v redact=%v", p, ok, redact)
	}
	// A key below a non-sensitive attribute is still reported in full.
	if got := walkPointerFull(path.Empty(), attrs, "/tags/k").safe; got != "/tags/k" {
		t.Errorf("safe = %q", got)
	}
	if got := walkPointerFull(path.Empty(), attrs, "/rules/0/token").safe; got != "/rules/0/token" {
		t.Errorf("safe = %q", got)
	}
}

func TestGatewayPointerIntoNestedSetIsRedacted(t *testing.T) {
	const canary = "canary-nset-77c1"
	attrs := contractAttrs()
	for _, ptr := range []string{"/nset/0/token", "/nset/0", "/smap/" + canary} {
		out := redactViolationDetail(attrs, ptr, "planned "+canary+", returned null")
		if strings.Contains(out, canary) {
			t.Errorf("%s: %q", ptr, out)
		}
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

// Nullness of a sensitive value is not printed either: a missing key under a
// sensitive map and a null returned for a sensitive attribute both read as the
// placeholder, never as null.
func TestSensitiveNullIsNeverPrinted(t *testing.T) {
	const canary = "canary-null-3e8d"
	attrs := contractAttrs()
	str := tftypes.String
	mp := func(kv map[string]string) tftypes.Value {
		vals := map[string]tftypes.Value{}
		for k, v := range kv {
			vals[k] = tftypes.NewValue(str, v)
		}
		return tftypes.NewValue(tftypes.Map{ElementType: str}, vals)
	}
	err := checkConsistent(mp(map[string]string{"a": "1", canary: "2"}), mp(map[string]string{"a": "1", "other": "2"}), "/smap")
	inc, ok := err.(*inconsistency)
	if !ok || inc.Pointer != "/smap/"+canary {
		t.Fatalf("got %v", err)
	}
	if got := inc.safePointer(attrs); got != "/smap" {
		t.Errorf("safe pointer %q", got)
	}
	got := inc.describe(attrs)
	if got != "planned (sensitive value), returned (sensitive value)" || strings.Contains(got, "null") || strings.Contains(got, canary) {
		t.Errorf("describe = %q", got)
	}

	err = checkConsistent(tftypes.NewValue(str, "x"), tftypes.NewValue(str, nil), "/secret")
	inc, ok = err.(*inconsistency)
	if !ok {
		t.Fatalf("got %v", err)
	}
	if got := inc.describe(attrs); got != "planned (sensitive value), returned (sensitive value)" {
		t.Errorf("describe = %q", got)
	}
}
