package link

import (
	"bytes"
	"encoding/json"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

// CarryPrior fills the named attributes of a handler's result state from
// the prior state where state has no value for them (absent or nil). Use it
// for values the service returns only once, such as a signing secret that
// only create returns: read and update then return the value Terraform
// already holds. Attributes that are null in prior stay as they are.
//
// See ADR 0012 and the authoring patterns ("Secrets returned once").
func CarryPrior(prior value.Object, state map[string]any, names ...string) {
	if state == nil || prior.IsNull() {
		return
	}
	for _, name := range names {
		if v, ok := state[name]; ok && v != nil {
			continue
		}
		if pv, ok := prior.Get(name); ok {
			state[name] = pv
		}
	}
}

// VersionChanged reports whether a version attribute (for example
// "password_version") changed from one non-null value to another between
// the prior and the planned state. An action driven by the version (rotate
// a secret, re-send a write-only value) fires on create and when this is
// true. A change from null to a value only records the version, so
// importing an object and then applying a configuration that sets the
// version does not repeat the action.
//
// See ADR 0012 and the authoring patterns ("Version-driven actions").
func VersionChanged(prior, planned value.Object, name string) bool {
	pv, ok := prior.Get(name)
	if !ok {
		return false
	}
	nv, ok := planned.Get(name)
	if !ok {
		return false
	}
	a, err1 := json.Marshal(pv)
	b, err2 := json.Marshal(nv)
	return err1 != nil || err2 != nil || !bytes.Equal(a, b)
}
