package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/client"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// privateKey stores the gateway's opaque private data in Terraform private state.
const privateKey = "terralink_gateway"

// resourceType is the immutable, prebuilt definition of one resource type.
type resourceType struct {
	link     *snapshot.Link
	typeID   string
	typeName string
	def      *schema.Resource // owned copy; never mutated
	fw       rschema.Schema
	tfType   tftypes.Type
	address  string

	// keepPrior lists the keep_prior attributes in unless_changed
	// dependency order (ADR 0012).
	keepPrior []string

	hasIdentity    bool
	identitySchema identityschema.Schema
	identityType   tftypes.Object
}

// linkResource is one framework resource instance (created per request).
type linkResource struct {
	rt   *resourceType
	inst *instance
}

var (
	_ resource.ResourceWithConfigure    = (*linkResource)(nil)
	_ resource.ResourceWithModifyPlan   = (*linkResource)(nil)
	_ resource.ResourceWithImportState  = (*linkResource)(nil)
	_ resource.ResourceWithUpgradeState = (*linkResource)(nil)
	_ resource.ResourceWithMoveState    = (*linkResource)(nil)
)

func (r *linkResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = r.rt.typeName
}

func (r *linkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.rt.fw
}

func (r *linkResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	inst, ok := req.ProviderData.(*instance)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("got %T", req.ProviderData))
		return
	}
	if inst.linkID != r.rt.link.ID() {
		resp.Diagnostics.AddError("Resource uses a provider configuration for another Link",
			fmt.Sprintf("%s belongs to %s (link %q), but its provider configuration is set up for link %q. "+
				"Add a provider block with link = %q and select it with the provider meta-argument, for example provider = %s.<alias>.",
				r.rt.typeName, r.rt.link.Name(), r.rt.link.ID(), inst.linkID, r.rt.link.ID(), strings.SplitN(r.rt.typeName, "_", 2)[0]))
		return
	}
	r.inst = inst
}

func (r *linkResource) ctx(ctx context.Context, op string) context.Context {
	return tflog.SetField(tflog.SetField(tflog.SetField(ctx, "terralink_link", r.rt.link.ID()), "terralink_type", r.rt.typeName), "terralink_op", op)
}

func (r *linkResource) ready(diags *diag.Diagnostics) bool {
	switch {
	case r.inst == nil:
		diags.AddError("Provider not configured", fmt.Sprintf("%s needs a configured terralink provider block for link %q.", r.rt.typeName, r.rt.link.ID()))
	case r.inst.unknown:
		diags.AddError("Provider configuration not known yet",
			"The provider block for link "+r.rt.link.ID()+" depends on values that are only known after apply (endpoint, headers, ca_pem or timeout). Use values known at plan time.")
	case r.inst.client == nil:
		diags.AddError("Provider not configured", "The provider configuration for link "+r.rt.link.ID()+" failed; see the previous errors.")
	default:
		return true
	}
	return false
}

func (r *linkResource) opName(op string) string { return op + " " + r.rt.typeName }

// ModifyPlan keeps prior values of keep_prior attributes, maintains the
// terralink_contract attribute and blocks writes to removed types.
func (r *linkResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		if r.rt.def.Lifecycle.DetachOnDelete && !req.State.Raw.IsNull() {
			resp.Diagnostics.AddWarning(fmt.Sprintf("Destroying %s only detaches it", r.rt.typeName),
				fmt.Sprintf("%s declares that deleting a %s removes only Terraform's management of it. The object itself remains in %s after destroy.",
					r.rt.link.Name(), r.rt.typeName, r.rt.link.Name()))
		}
		return // destroy
	}
	if r.rt.def.Removed != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("%s was removed from %s", r.rt.typeName, r.rt.link.Name()),
			r.rt.def.Removed.Message+"\n\nExisting instances can only be destroyed (remove the resource block) or forgotten with terraform state rm / a removed block.")
		return
	}
	plan := req.Plan.Raw
	if !req.State.Raw.IsNull() && len(r.rt.keepPrior) > 0 {
		var err error
		if plan, err = r.keepPrior(req.Config.Raw, plan, req.State.Raw); err != nil {
			resp.Diagnostics.AddError("Internal error planning "+r.rt.typeName, err.Error())
			return
		}
	}
	if r.rt.def.Lifecycle.DetachOnDelete && !req.State.Raw.IsNull() && r.replaces(plan, req.State.Raw) {
		resp.Diagnostics.AddWarning(fmt.Sprintf("Replacing %s only detaches the old object", r.rt.typeName),
			fmt.Sprintf("%s declares that deleting a %s removes only Terraform's management of it. Replacing it detaches the old object, which remains in %s, and then creates a new one.",
				r.rt.link.Name(), r.rt.typeName, r.rt.link.Name()))
	}
	contract := r.rt.link.Digest()
	if !req.State.Raw.IsNull() && sameExceptContract(plan, req.State.Raw) {
		if prior, ok := getAttr(req.State.Raw, ContractAttribute); ok && prior.IsKnown() && !prior.IsNull() {
			var s string
			_ = prior.As(&s)
			contract = s
		}
	}
	newPlan, err := withAttr(plan, ContractAttribute, tftypes.NewValue(tftypes.String, contract))
	if err != nil {
		resp.Diagnostics.AddError("Internal error planning "+r.rt.typeName, err.Error())
		return
	}
	resp.Plan.Raw = newPlan
}

// replaces reports whether the final plan changes, to a fully known value,
// an attribute (or nested attribute) that forces replacement: any
// configurable attribute when the type has no update, else those declared
// replace_on_change. The comparison runs at the exact attribute path, after
// keep_prior, so an unchanged or kept value does not count.
func (r *linkResource) replaces(plan, state tftypes.Value) bool {
	var pm, sm map[string]tftypes.Value
	if plan.As(&pm) != nil || state.As(&sm) != nil {
		return false
	}
	forceAll := !r.rt.def.Lifecycle.Update
	for name, a := range r.rt.def.Attributes {
		if attrForcesReplace(a, forceAll, pm[name], sm[name]) {
			return true
		}
	}
	return false
}

func attrForcesReplace(a *schema.Attribute, forceAll bool, pv, sv tftypes.Value) bool {
	if a.ReplaceOnChange || (forceAll && (a.Required || a.Optional)) {
		return pv.IsFullyKnown() && !pv.Equal(sv)
	}
	if len(a.Attributes) == 0 || !pv.IsFullyKnown() || pv.IsNull() || sv.IsNull() || !sv.IsFullyKnown() {
		return false
	}
	switch a.Nesting {
	case schema.NestingSingle:
		var pm, sm map[string]tftypes.Value
		if pv.As(&pm) != nil || sv.As(&sm) != nil {
			return false
		}
		for n, c := range a.Attributes {
			if attrForcesReplace(c, forceAll, pm[n], sm[n]) {
				return true
			}
		}
	case schema.NestingList:
		var pl, sl []tftypes.Value
		if pv.As(&pl) != nil || sv.As(&sl) != nil || len(pl) != len(sl) {
			return false
		}
		for i := range pl {
			if attrForcesReplace(&schema.Attribute{Attributes: a.Attributes, Nesting: schema.NestingSingle}, forceAll, pl[i], sl[i]) {
				return true
			}
		}
	case schema.NestingMap:
		var pm, sm map[string]tftypes.Value
		if pv.As(&pm) != nil || sv.As(&sm) != nil {
			return false
		}
		for k, e := range pm {
			if o, ok := sm[k]; ok && attrForcesReplace(&schema.Attribute{Attributes: a.Attributes, Nesting: schema.NestingSingle}, forceAll, e, o) {
				return true
			}
		}
	case schema.NestingSet:
		// Elements have no stable path: any child that forces replacement
		// makes the whole set compare.
		for _, c := range a.Attributes {
			if c.ReplaceOnChange || (forceAll && (c.Required || c.Optional)) {
				return !pv.Equal(sv)
			}
		}
	}
	return false
}

// keepPrior applies keep_prior to an update plan (ADR 0012). In dependency
// order, an unconfigured keep_prior attribute whose planned value is unknown
// takes its prior value, provided every unless_changed attribute is fully
// known and equal to its prior value. Create and destroy never get here, and
// Terraform re-plans the create half of a replacement with a null prior.
func (r *linkResource) keepPrior(config, plan, state tftypes.Value) (tftypes.Value, error) {
	var cm, pm, sm map[string]tftypes.Value
	if err := config.As(&cm); err != nil {
		return plan, err
	}
	if err := plan.As(&pm); err != nil {
		return plan, err
	}
	if err := state.As(&sm); err != nil {
		return plan, err
	}
	changed := false
outer:
	for _, name := range r.rt.keepPrior {
		if cv, ok := cm[name]; !ok || !cv.IsNull() {
			continue // configured (or unknown in configuration): the configuration wins
		}
		if pv, ok := pm[name]; !ok || pv.IsKnown() {
			continue // nothing to keep
		}
		prior, ok := sm[name]
		if !ok || !prior.IsFullyKnown() {
			continue
		}
		for _, dep := range r.rt.def.Attributes[name].KeepPrior.UnlessChanged {
			if !pm[dep].IsFullyKnown() || !pm[dep].Equal(sm[dep]) {
				continue outer
			}
		}
		pm[name] = prior
		changed = true
	}
	if !changed {
		return plan, nil
	}
	return tftypes.NewValue(plan.Type(), pm), nil
}

// sameExceptContract reports whether plan equals state on every attribute
// other than terralink_contract (no change will be applied).
func sameExceptContract(plan, state tftypes.Value) bool {
	var pm, sm map[string]tftypes.Value
	if plan.As(&pm) != nil || state.As(&sm) != nil {
		return false
	}
	for k, pv := range pm {
		if k == ContractAttribute {
			continue
		}
		if !pv.IsFullyKnown() || !pv.Equal(sm[k]) {
			return false
		}
	}
	return true
}

var skipContract = map[string]bool{ContractAttribute: true}

func (r *linkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	ctx = r.ctx(ctx, protocol.OpCreate)
	if !r.ready(&resp.Diagnostics) {
		return
	}
	cfg, _, err := toWire(req.Config.Raw, skipContract)
	planned, unknown, err2 := toWire(req.Plan.Raw, skipContract)
	if err = errors.Join(err, err2); err != nil {
		resp.Diagnostics.AddError("Internal error encoding "+r.rt.typeName, err.Error())
		return
	}
	pr := &protocol.ResourceRequest{Config: cfg, Planned: planned, UnknownPaths: unknown}
	idempotent := r.rt.def.Lifecycle.IdempotentCreate
	if idempotent {
		pr.IdempotencyKey = client.NewID()
	}
	out, err := r.inst.client.Resource(ctx, r.opName(protocol.OpCreate), r.rt.typeID, protocol.OpCreate, pr, idempotent)
	var ce *client.Error
	if errors.As(err, &ce) && ce.Ambiguous && len(r.rt.def.Lifecycle.NaturalKey) > 0 {
		out, err = r.recoverCreate(ctx, pr, &resp.Diagnostics)
	}
	if err != nil {
		if errors.As(err, &ce) && ce.Ambiguous {
			resp.Diagnostics.AddError("Create outcome unknown for "+r.rt.typeName,
				fmt.Sprintf("%v\n\nThe request may have reached %s and created the object even though no response arrived. "+
					"Before retrying, check whether it exists; if it does, import it (terraform import or an import block) instead of applying again, to avoid a duplicate.", err, r.rt.link.Name()))
			return
		}
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to create "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
		return
	}
	contract, _ := getAttr(req.Plan.Raw, ContractAttribute)
	final, pending, err := r.await(ctx, protocol.OpCreate, *pr, out)
	if err != nil && pending == nil {
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to create "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
		return
	}
	if pending != nil {
		saved := false
		if len(pending.State) > 0 {
			var d diag.Diagnostics
			if state, ok := r.decodeState(pending.State, contract, tftypes.Value{}, &d, "create"); ok {
				resp.State.Raw = state
				r.setIdentity(resp.Identity, state)
				setPrivate(ctx, resp.Private, pending.Private, &resp.Diagnostics)
				setMeta(ctx, resp.Private, meta{PendingOp: protocol.OpCreate, PendingID: pending.Operation.ID}, &resp.Diagnostics)
				saved = true
			}
		}
		summary, detail := r.stillRunning(protocol.OpCreate, pending, saved)
		if err != nil {
			detail = err.Error() + "\n\n" + detail
		}
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	state, ok := r.decodeState(final.State, contract, req.Plan.Raw, &resp.Diagnostics, "create")
	if !ok {
		return
	}
	resp.State.Raw = state
	r.setIdentity(resp.Identity, state)
	setPrivate(ctx, resp.Private, final.Private, &resp.Diagnostics)
	setMeta(ctx, resp.Private, written(), &resp.Diagnostics)
}

func (r *linkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	ctx = r.ctx(ctx, protocol.OpRead)
	if !r.ready(&resp.Diagnostics) {
		return
	}
	prior, _, err := toWire(req.State.Raw, skipContract)
	if err != nil {
		resp.Diagnostics.AddError("Internal error encoding "+r.rt.typeName, err.Error())
		return
	}
	priv, _ := req.Private.GetKey(ctx, privateKey)
	m := getMeta(ctx, req.Private)
	contract, _ := getAttr(req.State.Raw, ContractAttribute)
	// Identity is immutable, so the prior state determines it. Setting it
	// up front covers every path that keeps or removes the resource,
	// including state written before identity existed (or Terraform < 1.12).
	r.setIdentity(resp.Identity, req.State.Raw)
	base := protocol.ResourceRequest{Prior: prior, Private: priv}

	if m.PendingID != "" && (m.PendingOp == protocol.OpCreate || m.PendingOp == protocol.OpUpdate) {
		poll := base
		poll.Operation, poll.OperationID = m.PendingOp, m.PendingID
		res, err := r.inst.client.Resource(ctx, "poll "+m.PendingOp+" of "+r.rt.typeName, r.rt.typeID, protocol.OpPoll, &poll, true)
		switch {
		case err != nil && m.PendingOp == protocol.OpCreate && client.IsCode(err, protocol.CodeNotFound):
			tflog.Info(ctx, "TerraLink: pending create no longer exists; removing it from state")
			resp.State.RemoveResource(ctx)
			return
		case err != nil:
			addClientError(&resp.Diagnostics, path.Empty(), fmt.Sprintf("The pending %s of %s failed", m.PendingOp, r.rt.typeName), err, r.rt.link, r.rt.def.Attributes)
			return
		case res.Operation != nil:
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s of %s still in progress", m.PendingOp, r.rt.typeName),
				fmt.Sprintf("Operation %s has not finished yet; TerraLink keeps the last known state and checks again on the next refresh.", m.PendingID))
			return
		}
		state, ok := r.decodeState(res.State, contract, tftypes.Value{}, &resp.Diagnostics, "read")
		if !ok {
			return
		}
		resp.State.Raw = state
		r.setIdentity(resp.Identity, state)
		setPrivate(ctx, resp.Private, res.Private, &resp.Diagnostics)
		setMeta(ctx, resp.Private, written(), &resp.Diagnostics)
		return
	}

	out, err := r.inst.client.Resource(ctx, r.opName(protocol.OpRead), r.rt.typeID, protocol.OpRead, &base, false)
	if client.IsCode(err, protocol.CodeNotFound) {
		out, err = r.readAfterWrite(ctx, m, &base)
	}
	if client.IsCode(err, protocol.CodeNotFound) {
		tflog.Info(ctx, "TerraLink: remote object no longer exists; removing it from state")
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to read "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
		return
	}
	state, ok := r.decodeState(out.State, contract, tftypes.Value{}, &resp.Diagnostics, "read")
	if !ok {
		return
	}
	resp.State.Raw = state
	r.setIdentity(resp.Identity, state)
	setPrivate(ctx, resp.Private, out.Private, &resp.Diagnostics)
}

func (r *linkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	ctx = r.ctx(ctx, protocol.OpUpdate)
	if !r.ready(&resp.Diagnostics) {
		return
	}
	cfg, _, err1 := toWire(req.Config.Raw, skipContract)
	planned, unknown, err2 := toWire(req.Plan.Raw, skipContract)
	prior, _, err3 := toWire(req.State.Raw, skipContract)
	if err := errors.Join(err1, err2, err3); err != nil {
		resp.Diagnostics.AddError("Internal error encoding "+r.rt.typeName, err.Error())
		return
	}
	priv, _ := req.Private.GetKey(ctx, privateKey)
	pr := protocol.ResourceRequest{Config: cfg, Planned: planned, Prior: prior, UnknownPaths: unknown, Private: priv}
	out, err := r.inst.client.Resource(ctx, r.opName(protocol.OpUpdate), r.rt.typeID, protocol.OpUpdate, &pr, false)
	if err != nil {
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to update "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
		return
	}
	final, pending, err := r.await(ctx, protocol.OpUpdate, pr, out)
	if err != nil && pending == nil {
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to update "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
		return
	}
	if pending != nil {
		resp.State.Raw = req.State.Raw
		r.setIdentity(resp.Identity, req.State.Raw)
		setMeta(ctx, resp.Private, meta{PendingOp: protocol.OpUpdate, PendingID: pending.Operation.ID}, &resp.Diagnostics)
		summary, detail := r.stillRunning(protocol.OpUpdate, pending, true)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	contract, _ := getAttr(req.Plan.Raw, ContractAttribute)
	state, ok := r.decodeState(final.State, contract, req.Plan.Raw, &resp.Diagnostics, "update")
	if !ok {
		return
	}
	resp.State.Raw = state
	r.setIdentity(resp.Identity, state)
	setPrivate(ctx, resp.Private, final.Private, &resp.Diagnostics)
	setMeta(ctx, resp.Private, written(), &resp.Diagnostics)
}

func (r *linkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	ctx = r.ctx(ctx, protocol.OpDelete)
	if !r.ready(&resp.Diagnostics) {
		return
	}
	prior, _, err := toWire(req.State.Raw, skipContract)
	if err != nil {
		resp.Diagnostics.AddError("Internal error encoding "+r.rt.typeName, err.Error())
		return
	}
	priv, _ := req.Private.GetKey(ctx, privateKey)
	pr := protocol.ResourceRequest{Prior: prior, Private: priv}
	out, err := r.inst.client.Resource(ctx, r.opName(protocol.OpDelete), r.rt.typeID, protocol.OpDelete, &pr, false)
	if client.IsCode(err, protocol.CodeNotFound) {
		return
	}
	if err != nil {
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to delete "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
		return
	}
	_, pending, err := r.await(ctx, protocol.OpDelete, pr, out)
	if pending != nil {
		summary, detail := r.stillRunning(protocol.OpDelete, pending, false)
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	if err != nil && !client.IsCode(err, protocol.CodeNotFound) {
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to delete "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
	}
}

func (r *linkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	ctx = r.ctx(ctx, protocol.OpImport)
	if !r.rt.def.Lifecycle.Import {
		resp.Diagnostics.AddError("Import not supported", fmt.Sprintf("%s does not support import.", r.rt.typeName))
		return
	}
	if !r.ready(&resp.Diagnostics) {
		return
	}
	if req.ID == "" && req.Identity != nil && !req.Identity.Raw.IsNull() {
		r.importByIdentity(req, resp, tftypes.NewValue(tftypes.String, r.rt.link.Digest()), &resp.Diagnostics)
		return
	}
	out, err := r.inst.client.Resource(ctx, r.opName(protocol.OpImport), r.rt.typeID, protocol.OpImport, &protocol.ResourceRequest{ImportID: req.ID}, false)
	if err != nil {
		hint := ""
		if r.rt.def.Identity.ImportIDDescription != "" {
			hint = "\n\nExpected import ID: " + r.rt.def.Identity.ImportIDDescription
		}
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code == protocol.CodeNotFound {
			resp.Diagnostics.AddError("Cannot import "+r.rt.typeName, fmt.Sprintf("%s reports that no object has the ID %q.%s", r.rt.link.Name(), req.ID, hint))
			return
		}
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to import "+r.rt.typeName, err, r.rt.link, r.rt.def.Attributes)
		return
	}
	state, ok := r.decodeState(out.State, tftypes.NewValue(tftypes.String, r.rt.link.Digest()), tftypes.Value{}, &resp.Diagnostics, "import")
	if !ok {
		return
	}
	resp.State.Raw = state
	r.setIdentity(resp.Identity, state)
	setPrivate(ctx, resp.Private, out.Private, &resp.Diagnostics)
}

// decodeState converts a gateway state into the resource's Terraform value,
// adds the contract attribute and, for writes, checks plan consistency.
func (r *linkResource) decodeState(raw json.RawMessage, contract tftypes.Value, planned tftypes.Value, diags *diag.Diagnostics, op string) (tftypes.Value, bool) {
	if len(raw) == 0 {
		diags.AddError(fmt.Sprintf("%s returned no state", r.rt.link.Name()), fmt.Sprintf("The gateway answered the %s of %s without a state.", op, r.rt.typeName))
		return tftypes.Value{}, false
	}
	if bytes.Contains(raw, []byte(`"`+ContractAttribute+`"`)) {
		var probe map[string]json.RawMessage
		if json.Unmarshal(raw, &probe) == nil {
			if _, ok := probe[ContractAttribute]; ok {
				diags.AddError(fmt.Sprintf("%s returned a reserved attribute", r.rt.link.Name()),
					fmt.Sprintf("The %s response for %s sets %q, which only TerraLink manages.", op, r.rt.typeName, ContractAttribute))
				return tftypes.Value{}, false
			}
		}
	}
	v, err := fromWire(raw, r.rt.tfType)
	if err != nil {
		diags.AddError(fmt.Sprintf("%s returned state that does not match its contract", r.rt.link.Name()),
			fmt.Sprintf("The %s response for %s does not conform to %s version %s (%s): %v\n\nThis is a bug in the Link gateway; the provider never changes its schema to fit a response.",
				op, r.rt.typeName, r.rt.link.Name(), r.rt.link.Version(), r.rt.link.Digest(), err))
		return tftypes.Value{}, false
	}
	if !contract.IsKnown() || contract.IsNull() {
		contract = tftypes.NewValue(tftypes.String, r.rt.link.Digest())
	}
	v, err = withAttr(v, ContractAttribute, contract)
	if err != nil {
		diags.AddError("Internal error decoding "+r.rt.typeName, err.Error())
		return tftypes.Value{}, false
	}
	if planned.Type() != nil {
		if err := checkConsistent(planned, v, ""); err != nil {
			summary := fmt.Sprintf("%s changed a planned value", r.rt.link.Name())
			detail := fmt.Sprintf("After %s of %s, %v. Links must store configured values exactly as given (reject invalid input instead of normalizing it). This is a bug in the Link gateway.", op, r.rt.typeName, err)
			var inc *inconsistency
			if errors.As(err, &inc) {
				detail = fmt.Sprintf("After %s of %s, the gateway changed a planned value at %s: %s.\n\nLinks must store configured values exactly as given (reject invalid input instead of normalizing it). This is a bug in the Link gateway.\n\nError code: contract_violation",
					op, r.rt.typeName, inc.safePointer(r.rt.def.Attributes), inc.describe(r.rt.def.Attributes))
				if p, ok := pointerToPath(path.Empty(), r.rt.def.Attributes, inc.Pointer); ok {
					diags.AddAttributeError(p, summary, detail)
					return tftypes.Value{}, false
				}
			}
			diags.AddError(summary, detail)
			return tftypes.Value{}, false
		}
	}
	return v, true
}

type privateSetter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

func setPrivate(ctx context.Context, p privateSetter, data json.RawMessage, diags *diag.Diagnostics) {
	if len(data) == 0 || p == nil {
		return
	}
	diags.Append(p.SetKey(ctx, privateKey, data)...)
}

// UpgradeState applies the Link's declarative migrations.
func (r *linkResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	out := map[int64]resource.StateUpgrader{}
	for v := int64(0); v < r.rt.def.SchemaVersion; v++ {
		from := v
		out[from] = resource.StateUpgrader{StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			if req.RawState == nil || len(req.RawState.JSON) == 0 {
				resp.Diagnostics.AddError("Cannot upgrade "+r.rt.typeName, "The stored state has no JSON representation.")
				return
			}
			m, err := decodeObject(req.RawState.JSON)
			if err != nil {
				resp.Diagnostics.AddError("Cannot upgrade "+r.rt.typeName, err.Error())
				return
			}
			if err := applyMigrations(r.rt.def, from, m); err != nil {
				resp.Diagnostics.AddError("Cannot upgrade "+r.rt.typeName, err.Error())
				return
			}
			raw, _ := json.Marshal(m)
			v, err := fromWire(raw, r.rt.tfType)
			if err != nil {
				resp.Diagnostics.AddError("Cannot upgrade "+r.rt.typeName,
					fmt.Sprintf("After applying %s's migrations from schema version %d to %d, the state does not match the current contract: %v. The Link must declare a migration (rename, drop, set_default) for this change.",
						r.rt.link.Name(), from, r.rt.def.SchemaVersion, err))
				return
			}
			resp.State.Raw = v
		}}
	}
	return out
}

func decodeObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, fmt.Errorf("stored state is not a JSON object: %v", err)
	}
	return m, nil
}

// applyMigrations transforms raw state from version "from" to the current
// schema version using the declared operations.
func applyMigrations(def *schema.Resource, from int64, m map[string]any) error {
	byFrom := map[int64]schema.Migration{}
	for _, mig := range def.Migrations {
		byFrom[mig.From] = mig
	}
	for v := from; v < def.SchemaVersion; v++ {
		mig, ok := byFrom[v]
		if !ok {
			continue
		}
		for _, op := range mig.Ops {
			switch {
			case op.Rename != nil:
				if val, ok := m[op.Rename.From]; ok {
					m[op.Rename.To] = val
					delete(m, op.Rename.From)
				}
			case op.Drop != nil:
				delete(m, op.Drop.Attribute)
			case op.SetDefault != nil:
				if cur, ok := m[op.SetDefault.Attribute]; !ok || cur == nil {
					a := def.Attributes[op.SetDefault.Attribute]
					if a == nil {
						return fmt.Errorf("migration from version %d sets unknown attribute %q", v, op.SetDefault.Attribute)
					}
					m[op.SetDefault.Attribute] = normalizeDefault(a.Spec(), op.SetDefault.Value)
				}
			}
		}
	}
	return nil
}

var typeNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*_([a-z][a-z0-9]*)_(.+)$`)

// MoveState accepts "moved" blocks from the same Link type under another
// prefix (for example after changing prefix in terralink.hcl).
func (r *linkResource) MoveState(context.Context) []resource.StateMover {
	return []resource.StateMover{{StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
		mm := typeNamePattern.FindStringSubmatch(req.SourceTypeName)
		if mm == nil || mm[1] != r.rt.link.ID() || mm[2] != r.rt.typeID || !sameProviderType(req.SourceProviderAddress, r.rt.address) {
			return // not ours: let Terraform report an unsupported move
		}
		if req.SourceSchemaVersion != r.rt.def.SchemaVersion {
			resp.Diagnostics.AddError("Cannot move "+req.SourceTypeName,
				fmt.Sprintf("The source state has schema version %d but %s uses %d. Apply once to upgrade the source before moving it.", req.SourceSchemaVersion, r.rt.typeName, r.rt.def.SchemaVersion))
			return
		}
		if req.SourceRawState == nil {
			resp.Diagnostics.AddError("Cannot move "+req.SourceTypeName, "The source state is empty.")
			return
		}
		v, err := fromWire(req.SourceRawState.JSON, r.rt.tfType)
		if err != nil {
			resp.Diagnostics.AddError("Cannot move "+req.SourceTypeName, err.Error())
			return
		}
		resp.TargetState.Raw = v
		if req.SourcePrivate != nil {
			resp.TargetPrivate = req.SourcePrivate
		}
	}}}
}

// addClientError reports a protocol failure, attaching gateway diagnostics
// to attributes when they carry a path.
func addClientError(diags *diag.Diagnostics, base path.Path, summary string, err error, l *snapshot.Link, attrs map[string]*schema.Attribute) {
	var ce *client.Error
	if !errors.As(err, &ce) {
		diags.AddError(summary, err.Error())
		return
	}
	ref := ""
	if ce.RequestID != "" {
		ref = "\n\nRequest ID: " + ce.RequestID
	}
	ctxInfo := fmt.Sprintf("\nLink: %s %s (%s)", l.Name(), l.Version(), l.Digest())
	if ce.Code == protocol.CodeIncompatibleContract {
		detail := "The gateway does not serve the Link contract this project is pinned to."
		if len(ce.Diagnostics) > 0 {
			detail = ce.Diagnostics[0].Summary
			if ce.Diagnostics[0].Detail != "" {
				detail += "\n" + ce.Diagnostics[0].Detail
			}
		}
		diags.AddError(summary+": incompatible Link contract", detail+"\n\nTerraLink never adopts a different schema at runtime. Either ask the Link owner to keep serving the pinned contract, or adopt the new definitions explicitly (update the digest pin in terralink.hcl or refresh .terralink.cache with TERRALINK_REFRESH) and re-run terraform."+ctxInfo+ref)
		return
	}
	if len(ce.Diagnostics) == 0 {
		diags.AddError(summary, err.Error()+ctxInfo+ref)
		return
	}
	for _, d := range ce.Diagnostics {
		detail := d.Detail
		if d.Code == protocol.CodeContractViolation {
			detail = redactViolationDetail(attrs, d.Path, detail)
		}
		if d.Code != "" {
			detail = strings.TrimSpace(detail + "\n\nError code: " + d.Code)
		}
		detail += ctxInfo + ref
		p, hasPath := pointerToPath(base, attrs, d.Path)
		if hasPath && d.Code == protocol.CodeContractViolation && !p.Equal(base) {
			// Terraform can only point at configured attributes, so name
			// the attribute in the text too (a kept or computed value is
			// often not in the configuration).
			detail = "Attribute: " + p.String() + "\n" + detail
		}
		s := summary + ": " + d.Summary
		switch {
		case d.Severity == protocol.SeverityWarning && hasPath:
			diags.AddAttributeWarning(p, s, detail)
		case d.Severity == protocol.SeverityWarning:
			diags.AddWarning(s, detail)
		case hasPath:
			diags.AddAttributeError(p, s, detail)
		default:
			diags.AddError(s, detail)
		}
	}
}

// redactViolationDetail makes sure a contract_violation detail received from
// a gateway cannot print sensitive values, whatever that gateway is: a
// pointer under a sensitive or write-only attribute, or a rendered
// collection under an attribute that holds sensitive fields, is replaced.
func redactViolationDetail(attrs map[string]*schema.Attribute, ptr, detail string) string {
	w := walkPointerFull(path.Empty(), attrs, ptr)
	if w.redact || (w.early && w.reached != nil && holdsSensitive(w.reached)) {
		return "planned " + sensitivePlaceholder + ", returned " + sensitivePlaceholder
	}
	if strings.ContainsAny(detail, "{[") {
		top := strings.SplitN(strings.TrimPrefix(ptr, "/"), "/", 2)[0]
		if a := attrs[top]; ptr == "" || a == nil || holdsSensitive(a) {
			return "planned and returned values are not shown: they may contain sensitive data"
		}
	}
	return detail
}

func holdsSensitive(a *schema.Attribute) bool {
	if a.Sensitive || a.WriteOnly {
		return true
	}
	for _, c := range a.Attributes {
		if c != nil && holdsSensitive(c) {
			return true
		}
	}
	return false
}

// pointerCursor is a position while resolving a JSON Pointer against a
// schema: an attribute (a), a collection element or object field type (t),
// or the attributes of a nested object (fields).
type pointerCursor struct {
	a      *schema.Attribute
	t      *schema.TypeSpec
	fields map[string]*schema.Attribute
}

// pointerToPath converts a JSON Pointer to a framework path using the
// attributes of the resource or data source: nested pointers become
// AtName / AtListIndex / AtMapKey steps. A pointer into a set attaches to
// the set, since set elements cannot be addressed. It reports false when
// the pointer names no attribute.
func pointerToPath(base path.Path, attrs map[string]*schema.Attribute, ptr string) (path.Path, bool) {
	p, ok, _ := walkPointer(base, attrs, ptr)
	return p, ok
}

// walkPointer is pointerToPath that also reports whether any attribute on
// the way is sensitive or write-only, so values at the pointer must not be
// printed.
func walkPointer(base path.Path, attrs map[string]*schema.Attribute, ptr string) (path.Path, bool, bool) {
	w := walkPointerFull(base, attrs, ptr)
	return w.path, w.ok, w.redact
}

// pointerWalk is the result of walkPointerFull.
type pointerWalk struct {
	path   path.Path
	ok     bool
	redact bool
	// safe is the pointer cut at the first sensitive or write-only
	// attribute: segments below it (map keys, set positions) can be secrets
	// themselves, so only this prefix may be printed.
	safe string
	// early reports that segments of the pointer were left unresolved, and
	// reached is the attribute the walk stopped at (nil if none).
	early   bool
	reached *schema.Attribute
}

// walkPointerFull resolves ptr against attrs. Once the walk is under a
// sensitive or write-only attribute it stops adding segments: the path and
// the safe pointer end at that attribute.
func walkPointerFull(base path.Path, attrs map[string]*schema.Attribute, ptr string) pointerWalk {
	if ptr == "" || ptr == "/" {
		return pointerWalk{path: base, safe: ptr}
	}
	unescape := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~") }
	parts := strings.Split(strings.TrimPrefix(ptr, "/"), "/")
	name := unescape(parts[0])
	if name == "" {
		return pointerWalk{path: base, safe: ptr}
	}
	p := path.Root(name)
	a := attrs[name]
	if a == nil {
		return pointerWalk{path: p, ok: true, safe: ptr}
	}
	if a.Sensitive || a.WriteOnly {
		return pointerWalk{path: p, ok: true, redact: true, safe: "/" + parts[0], early: len(parts) > 1, reached: a}
	}
	cur := pointerCursor{a: a, t: a.Spec()}
	stop := func(i int) pointerWalk {
		return pointerWalk{path: p, ok: true, safe: ptr, early: true, reached: cur.a}
	}
	for i, raw := range parts[1:] {
		seg := unescape(raw)
		var child *schema.Attribute
		var next pointerCursor
		switch {
		case cur.fields != nil:
			child = cur.fields[seg]
			if child == nil {
				return stop(i)
			}
			p = p.AtName(seg)
			next = pointerCursor{a: child, t: child.Spec()}
		case cur.t == nil:
			return stop(i)
		default:
			switch cur.t.Type {
			case schema.TypeList:
				idx, err := strconv.Atoi(seg)
				if err != nil {
					return stop(i)
				}
				p = p.AtListIndex(idx)
				next = elementCursor(cur)
			case schema.TypeMap:
				p = p.AtMapKey(seg)
				next = elementCursor(cur)
			case schema.TypeObject:
				if cur.a != nil && cur.a.Type == schema.TypeNested {
					child = cur.a.Attributes[seg]
					if child == nil {
						return stop(i)
					}
					next = pointerCursor{a: child, t: child.Spec()}
				} else if ft := cur.t.Fields[seg]; ft != nil {
					next = pointerCursor{t: ft}
				} else {
					return stop(i)
				}
				p = p.AtName(seg)
			default:
				// Sets and scalars: attach to what has been resolved.
				return stop(i)
			}
		}
		if next.a != nil && (next.a.Sensitive || next.a.WriteOnly) {
			return pointerWalk{path: p, ok: true, redact: true, safe: "/" + strings.Join(parts[:i+2], "/"), early: i+2 < len(parts), reached: next.a}
		}
		cur = next
	}
	return pointerWalk{path: p, ok: true, safe: ptr}
}

// elementCursor is the cursor for an element of the collection at cur.
func elementCursor(cur pointerCursor) pointerCursor {
	if cur.a != nil && cur.a.Type == schema.TypeNested {
		return pointerCursor{fields: cur.a.Attributes}
	}
	return pointerCursor{t: cur.t.Element}
}

// sameProviderType reports whether a source provider address refers to the
// TerraLink provider. Only the type segment is compared: the same provider
// is installed from different hosts and namespaces (Terraform Registry,
// OpenTofu registry, private registries and mirrors), and a moved block
// must work regardless of where it came from.
func sameProviderType(source, own string) bool {
	typeOf := func(addr string) string {
		if i := strings.LastIndex(addr, "/"); i >= 0 {
			return addr[i+1:]
		}
		return addr
	}
	return source != "" && typeOf(source) == typeOf(own)
}
