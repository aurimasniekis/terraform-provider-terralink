package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Resource identity (Terraform 1.12+) exposes a type's identity attributes
// as Terraform resource identity, which enables import blocks with
// `identity = {...}` and identity-aware tooling. Terraform rejects identity
// changes during refresh and plan, so identity is advertised only when every
// identity attribute is immutable for the life of the object.

// identityImmutable reports whether a type's identity can never change.
func identityImmutable(def *schema.Resource) bool {
	if len(def.Identity.Attributes) == 0 {
		return false
	}
	for _, name := range def.Identity.Attributes {
		a := def.Attributes[name]
		switch {
		case a == nil:
			return false
		case a.Computed && a.Stable && !a.Optional:
		case a.Required && (a.ReplaceOnChange || !def.Lifecycle.Update):
		default:
			return false
		}
	}
	return true
}

// buildIdentity returns the identity schema and its Terraform type, or
// ok=false when the type does not qualify.
func buildIdentity(def *schema.Resource) (identityschema.Schema, tftypes.Object, bool) {
	if !identityImmutable(def) {
		return identityschema.Schema{}, tftypes.Object{}, false
	}
	s := identityschema.Schema{Attributes: map[string]identityschema.Attribute{}}
	types := map[string]tftypes.Type{}
	for _, name := range def.Identity.Attributes {
		a := def.Attributes[name]
		desc, _ := attrDocs(a)
		switch a.Type {
		case schema.TypeString:
			s.Attributes[name] = identityschema.StringAttribute{RequiredForImport: true, Description: desc}
			types[name] = tftypes.String
		case schema.TypeInt64:
			s.Attributes[name] = identityschema.Int64Attribute{RequiredForImport: true, Description: desc}
			types[name] = tftypes.Number
		default:
			return identityschema.Schema{}, tftypes.Object{}, false
		}
	}
	return s, tftypes.Object{AttributeTypes: types}, true
}

// identityResource is a linkResource whose type supports resource identity.
type identityResource struct{ *linkResource }

var _ resource.ResourceWithIdentity = identityResource{}

// IdentitySchema implements resource.ResourceWithIdentity.
func (r identityResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = r.rt.identitySchema
}

// setIdentity derives the identity from a state. It does nothing for types
// without identity, for Terraform versions without identity support (nil
// target), and while identity values are not known yet.
func (r *linkResource) setIdentity(target *tfsdk.ResourceIdentity, state tftypes.Value) {
	if target == nil || !r.rt.hasIdentity {
		return
	}
	vals := map[string]tftypes.Value{}
	for _, name := range r.rt.def.Identity.Attributes {
		v, ok := getAttr(state, name)
		if !ok || !v.IsKnown() || v.IsNull() {
			return
		}
		vals[name] = v
	}
	target.Raw = tftypes.NewValue(r.rt.identityType, vals)
}

// importByIdentity builds a state holding only the identity attributes; the
// read Terraform performs after every import fetches the rest from the
// gateway, which must locate an object from its identity attributes alone.
func (r *linkResource) importByIdentity(req resource.ImportStateRequest, resp *resource.ImportStateResponse, contract tftypes.Value, diags *diag.Diagnostics) {
	if !r.rt.hasIdentity {
		diags.AddError("Import by identity not supported",
			fmt.Sprintf("%s has no immutable identity; import it with an import ID instead.", r.rt.typeName))
		return
	}
	var ident map[string]tftypes.Value
	if err := req.Identity.Raw.As(&ident); err != nil {
		diags.AddError("Invalid identity", err.Error())
		return
	}
	objType := r.rt.tfType.(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, t := range objType.AttributeTypes {
		vals[name] = tftypes.NewValue(t, nil)
	}
	for _, name := range r.rt.def.Identity.Attributes {
		v, ok := ident[name]
		if !ok || !v.IsKnown() || v.IsNull() {
			diags.AddError("Incomplete identity", fmt.Sprintf("Importing %s by identity requires %q.", r.rt.typeName, name))
			return
		}
		vals[name] = v
	}
	vals[ContractAttribute] = contract
	resp.State.Raw = tftypes.NewValue(objType, vals)
	resp.Identity.Raw = req.Identity.Raw
}
