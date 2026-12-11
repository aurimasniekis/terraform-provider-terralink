package link_test

import (
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

func TestVersionChanged(t *testing.T) {
	obj := func(v any) value.Object { return value.MustEncode(map[string]any{"name": "a", "secret_version": v}) }
	cases := []struct {
		name           string
		prior, planned value.Object
		want           bool
	}{
		{"null to value only records", obj(nil), obj(1), false},
		{"value to another value fires", obj(1), obj(2), true},
		{"unchanged does nothing", obj(2), obj(2), false},
		{"value to null does nothing", obj(2), obj(nil), false},
		{"no prior state (create)", value.Object{}, obj(1), false},
		{"string versions", obj("v1"), obj("v2"), true},
	}
	for _, tc := range cases {
		if got := link.VersionChanged(tc.prior, tc.planned, "secret_version"); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCarryPrior(t *testing.T) {
	prior := value.MustEncode(map[string]any{"secret": "s3cr3t", "other": "o", "empty": nil})
	state := map[string]any{"secret": nil, "other": "new"}
	link.CarryPrior(prior, state, "secret", "other", "empty", "missing")
	if state["secret"] != "s3cr3t" {
		t.Errorf("secret = %v, want carried from prior", state["secret"])
	}
	if state["other"] != "new" {
		t.Errorf("other = %v: a returned value must win", state["other"])
	}
	if v, ok := state["empty"]; ok && v != nil {
		t.Errorf("empty = %v, want left alone", v)
	}
	link.CarryPrior(value.Object{}, state, "secret") // null prior (create): no-op
	link.CarryPrior(prior, nil, "secret")            // nil state: no panic
}
