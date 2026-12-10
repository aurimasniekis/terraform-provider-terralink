package provider

import (
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func TestIdentityOnlyWhenImmutable(t *testing.T) {
	str := func(a schema.Attribute) *schema.Attribute { a.Type = schema.TypeString; return &a }
	cases := map[string]struct {
		attr   *schema.Attribute
		update bool
		want   bool
	}{
		"stable computed id":            {str(schema.Attribute{Computed: true, Stable: true}), true, true},
		"computed but not stable":       {str(schema.Attribute{Computed: true}), true, false},
		"optional+computed":             {str(schema.Attribute{Optional: true, Computed: true, Stable: true}), true, false},
		"required, replace on change":   {str(schema.Attribute{Required: true, ReplaceOnChange: true}), true, true},
		"required, updatable in place":  {str(schema.Attribute{Required: true}), true, false},
		"required, type without update": {str(schema.Attribute{Required: true}), false, true},
		"int64 stable computed":         {&schema.Attribute{Type: schema.TypeInt64, Computed: true, Stable: true}, true, true},
	}
	for name, tc := range cases {
		def := &schema.Resource{
			Identity:   schema.Identity{Attributes: []string{"id"}},
			Lifecycle:  schema.Lifecycle{Update: tc.update},
			Attributes: map[string]*schema.Attribute{"id": tc.attr},
		}
		if got := identityImmutable(def); got != tc.want {
			t.Errorf("%s: identityImmutable = %v, want %v", name, got, tc.want)
		}
		if _, _, ok := buildIdentity(def); ok != tc.want {
			t.Errorf("%s: buildIdentity ok = %v", name, ok)
		}
	}
}
