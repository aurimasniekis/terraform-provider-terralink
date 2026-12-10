package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/numberdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/numberplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// ContractAttribute is the computed attribute TerraLink adds to every
// resource. It records the contract digest the instance was last written
// with. Because Terraform re-plans during apply and requires the final plan
// to match a saved plan, a contract change between plan and apply surfaces
// as a plan inconsistency on this attribute instead of being applied
// silently.
const ContractAttribute = "terralink_contract"

const contractDescription = "Contract digest of the Link definition this instance was last created, updated or imported with. Managed by TerraLink."

// buildResourceSchema converts a Link resource definition into a framework
// schema. It runs once per process while the provider is constructed.
func buildResourceSchema(linkName string, r *schema.Resource) (rschema.Schema, error) {
	attrs := map[string]rschema.Attribute{}
	for _, name := range sortedKeys(r.Attributes) {
		a, err := resourceAttribute(r.Attributes[name], !r.Lifecycle.Update)
		if err != nil {
			return rschema.Schema{}, fmt.Errorf("attribute %q: %w", name, err)
		}
		attrs[name] = a
	}
	attrs[ContractAttribute] = rschema.StringAttribute{Computed: true, Description: contractDescription, MarkdownDescription: contractDescription}
	desc, md := typeDocs(linkName, &r.Docs)
	s := rschema.Schema{
		Version:             r.SchemaVersion,
		Attributes:          attrs,
		Description:         desc,
		MarkdownDescription: md,
	}
	if r.Deprecation != nil {
		s.DeprecationMessage = deprecationText(r.Deprecation)
	}
	if r.Removed != nil {
		s.DeprecationMessage = "REMOVED: " + r.Removed.Message + " Existing instances can only be destroyed or removed from state."
	}
	return s, nil
}

// buildDataSourceSchema converts a Link data source definition.
func buildDataSourceSchema(linkName string, d *schema.DataSource) (dschema.Schema, error) {
	attrs := map[string]dschema.Attribute{}
	for _, name := range sortedKeys(d.Attributes) {
		a, err := dataSourceAttribute(d.Attributes[name])
		if err != nil {
			return dschema.Schema{}, fmt.Errorf("attribute %q: %w", name, err)
		}
		attrs[name] = a
	}
	desc, md := typeDocs(linkName, &d.Docs)
	s := dschema.Schema{Attributes: attrs, Description: desc, MarkdownDescription: md}
	if d.Deprecation != nil {
		s.DeprecationMessage = deprecationText(d.Deprecation)
	}
	return s, nil
}

func typeDocs(linkName string, d *schema.Docs) (string, string) {
	desc := d.Summary
	md := d.DescriptionMD
	if md == "" {
		md = desc
	}
	suffix := " Provided by " + linkName + " through TerraLink."
	if desc == "" {
		desc = strings.TrimSpace(suffix)
	} else {
		desc += suffix
	}
	if md == "" {
		md = strings.TrimSpace(suffix)
	} else {
		md += "\n\n" + strings.TrimSpace(suffix)
	}
	return desc, md
}

// deprecationText renders a deprecation as sentences, for example
// "Has no effect. Deprecated since 1.2.0. Replacement: remove the
// attribute. Scheduled for removal after 2.0.0."
func deprecationText(d *schema.Deprecation) string {
	parts := []string{sentence(d.Message)}
	if d.Since != "" {
		parts = append(parts, "Deprecated since "+d.Since+".")
	}
	if d.Replacement != "" {
		parts = append(parts, "Replacement: "+sentence(d.Replacement))
	}
	if d.RemovalAfter != "" {
		parts = append(parts, "Scheduled for removal after "+d.RemovalAfter+".")
	}
	return strings.Join(parts, " ")
}

// sentence ensures a final period. Case is kept: messages often start
// with an attribute name.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "!") && !strings.HasSuffix(s, "?") {
		s += "."
	}
	return s
}

func attrDocs(a *schema.Attribute) (string, string) {
	desc := a.Description
	md := a.DescriptionMD
	if md == "" {
		md = desc
	}
	if a.Validators != nil && len(a.Validators.OneOf) > 0 {
		quoted := make([]string, len(a.Validators.OneOf))
		for i, v := range a.Validators.OneOf {
			quoted[i] = "`" + v + "`"
		}
		extra := "Allowed values: " + strings.Join(a.Validators.OneOf, ", ") + "."
		if desc != "" {
			desc += " "
		}
		desc += extra
		if md != "" {
			md += " "
		}
		md += "Allowed values: " + strings.Join(quoted, ", ") + "."
	}
	return desc, md
}

// specType converts a value type to a framework attr.Type.
func specType(t *schema.TypeSpec) attr.Type {
	switch t.Type {
	case schema.TypeString:
		return types.StringType
	case schema.TypeBool:
		return types.BoolType
	case schema.TypeInt64:
		return types.Int64Type
	case schema.TypeNumber:
		return types.NumberType
	case schema.TypeList:
		return types.ListType{ElemType: specType(t.Element)}
	case schema.TypeSet:
		return types.SetType{ElemType: specType(t.Element)}
	case schema.TypeMap:
		return types.MapType{ElemType: specType(t.Element)}
	case schema.TypeObject:
		fields := map[string]attr.Type{}
		for k, f := range t.Fields {
			fields[k] = specType(f)
		}
		return types.ObjectType{AttrTypes: fields}
	}
	panic("terralink: unsupported type " + t.Type) // prevented by schema validation
}

// defaultValue converts a schema default (JSON) into a framework value.
func defaultValue(a *schema.Attribute, t attr.Type) (attr.Value, error) {
	g := normalizeDefault(a.Spec(), a.Default)
	tv, err := fromGeneric(g, t.TerraformType(context.Background()), "")
	if err != nil {
		return nil, err
	}
	return t.ValueFromTerraform(context.Background(), tv)
}

// normalizeDefault turns schema-document number encodings (decimal strings
// for "number", json.Number or Go ints for int64) into wire encodings.
func normalizeDefault(t *schema.TypeSpec, v any) any {
	if v == nil {
		return nil
	}
	switch t.Type {
	case schema.TypeNumber:
		if s, ok := v.(string); ok {
			return json.Number(s)
		}
	case schema.TypeInt64:
		switch n := v.(type) {
		case json.Number:
			return n
		case float64:
			return json.Number(fmt.Sprintf("%.0f", n))
		case int64:
			return json.Number(fmt.Sprint(n))
		case int:
			return json.Number(fmt.Sprint(n))
		}
	case schema.TypeList, schema.TypeSet:
		if arr, ok := v.([]any); ok {
			out := make([]any, len(arr))
			for i, e := range arr {
				out[i] = normalizeDefault(t.Element, e)
			}
			return out
		}
	case schema.TypeMap:
		if m, ok := v.(map[string]any); ok {
			out := map[string]any{}
			for k, e := range m {
				out[k] = normalizeDefault(t.Element, e)
			}
			return out
		}
	case schema.TypeObject:
		if m, ok := v.(map[string]any); ok {
			out := map[string]any{}
			for k, e := range m {
				if ft, ok := t.Fields[k]; ok {
					out[k] = normalizeDefault(ft, e)
				}
			}
			return out
		}
	}
	return v
}

func ptrInt(p *int64) int { return int(*p) }

func lengthValidators(v *schema.Validators) []validator.String {
	if v == nil {
		return nil
	}
	var out []validator.String
	switch {
	case v.MinLength != nil && v.MaxLength != nil:
		out = append(out, stringvalidator.LengthBetween(ptrInt(v.MinLength), ptrInt(v.MaxLength)))
	case v.MinLength != nil:
		out = append(out, stringvalidator.LengthAtLeast(ptrInt(v.MinLength)))
	case v.MaxLength != nil:
		out = append(out, stringvalidator.LengthAtMost(ptrInt(v.MaxLength)))
	}
	if v.Pattern != "" {
		out = append(out, stringvalidator.RegexMatches(regexp.MustCompile(v.Pattern), "must match the pattern "+v.Pattern))
	}
	if len(v.OneOf) > 0 {
		out = append(out, stringvalidator.OneOf(v.OneOf...))
	}
	return out
}

func int64Validators(v *schema.Validators) []validator.Int64 {
	if v == nil {
		return nil
	}
	switch {
	case v.Min != nil && v.Max != nil:
		return []validator.Int64{int64validator.Between(*v.Min, *v.Max)}
	case v.Min != nil:
		return []validator.Int64{int64validator.AtLeast(*v.Min)}
	case v.Max != nil:
		return []validator.Int64{int64validator.AtMost(*v.Max)}
	}
	return nil
}

func listValidators(v *schema.Validators) []validator.List {
	if v == nil {
		return nil
	}
	switch {
	case v.MinItems != nil && v.MaxItems != nil:
		return []validator.List{listvalidator.SizeBetween(ptrInt(v.MinItems), ptrInt(v.MaxItems))}
	case v.MinItems != nil:
		return []validator.List{listvalidator.SizeAtLeast(ptrInt(v.MinItems))}
	case v.MaxItems != nil:
		return []validator.List{listvalidator.SizeAtMost(ptrInt(v.MaxItems))}
	}
	return nil
}

func setValidators(v *schema.Validators) []validator.Set {
	if v == nil {
		return nil
	}
	switch {
	case v.MinItems != nil && v.MaxItems != nil:
		return []validator.Set{setvalidator.SizeBetween(ptrInt(v.MinItems), ptrInt(v.MaxItems))}
	case v.MinItems != nil:
		return []validator.Set{setvalidator.SizeAtLeast(ptrInt(v.MinItems))}
	case v.MaxItems != nil:
		return []validator.Set{setvalidator.SizeAtMost(ptrInt(v.MaxItems))}
	}
	return nil
}

func mapValidators(v *schema.Validators) []validator.Map {
	if v == nil {
		return nil
	}
	switch {
	case v.MinItems != nil && v.MaxItems != nil:
		return []validator.Map{mapvalidator.SizeBetween(ptrInt(v.MinItems), ptrInt(v.MaxItems))}
	case v.MinItems != nil:
		return []validator.Map{mapvalidator.SizeAtLeast(ptrInt(v.MinItems))}
	case v.MaxItems != nil:
		return []validator.Map{mapvalidator.SizeAtMost(ptrInt(v.MaxItems))}
	}
	return nil
}

// resourceAttribute converts one attribute. forceReplace marks every
// configurable attribute as replace-on-change (resources without update).
func resourceAttribute(a *schema.Attribute, forceReplace bool) (rschema.Attribute, error) {
	desc, md := attrDocs(a)
	dep := ""
	if a.Deprecation != nil {
		dep = deprecationText(a.Deprecation)
	}
	replace := a.ReplaceOnChange || (forceReplace && (a.Required || a.Optional))
	stable := a.Stable && a.Computed
	var dflt attr.Value
	if a.Default != nil {
		t := specType(a.Spec())
		v, err := defaultValue(a, t)
		if err != nil {
			return nil, fmt.Errorf("default: %w", err)
		}
		dflt = v
	}

	switch a.Type {
	case schema.TypeString:
		out := rschema.StringAttribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive, WriteOnly: a.WriteOnly,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: lengthValidators(a.Validators)}
		if replace {
			out.PlanModifiers = append(out.PlanModifiers, stringplanmodifier.RequiresReplace())
		}
		if stable {
			out.PlanModifiers = append(out.PlanModifiers, stringplanmodifier.UseStateForUnknown())
		}
		if dflt != nil {
			out.Default = stringdefault.StaticString(dflt.(basetypes.StringValue).ValueString())
		}
		return out, nil
	case schema.TypeBool:
		out := rschema.BoolAttribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive, WriteOnly: a.WriteOnly,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep}
		if replace {
			out.PlanModifiers = append(out.PlanModifiers, boolplanmodifier.RequiresReplace())
		}
		if stable {
			out.PlanModifiers = append(out.PlanModifiers, boolplanmodifier.UseStateForUnknown())
		}
		if dflt != nil {
			out.Default = booldefault.StaticBool(dflt.(basetypes.BoolValue).ValueBool())
		}
		return out, nil
	case schema.TypeInt64:
		out := rschema.Int64Attribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive, WriteOnly: a.WriteOnly,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: int64Validators(a.Validators)}
		if replace {
			out.PlanModifiers = append(out.PlanModifiers, int64planmodifier.RequiresReplace())
		}
		if stable {
			out.PlanModifiers = append(out.PlanModifiers, int64planmodifier.UseStateForUnknown())
		}
		if dflt != nil {
			out.Default = int64default.StaticInt64(dflt.(basetypes.Int64Value).ValueInt64())
		}
		return out, nil
	case schema.TypeNumber:
		out := rschema.NumberAttribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive, WriteOnly: a.WriteOnly,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep}
		if replace {
			out.PlanModifiers = append(out.PlanModifiers, numberplanmodifier.RequiresReplace())
		}
		if stable {
			out.PlanModifiers = append(out.PlanModifiers, numberplanmodifier.UseStateForUnknown())
		}
		if dflt != nil {
			out.Default = numberdefault.StaticBigFloat(new(big.Float).Copy(dflt.(basetypes.NumberValue).ValueBigFloat()))
		}
		return out, nil
	case schema.TypeList:
		out := rschema.ListAttribute{ElementType: specType(a.Element), Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive, WriteOnly: a.WriteOnly,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: listValidators(a.Validators)}
		out.PlanModifiers = listMods(replace, stable)
		if dflt != nil {
			out.Default = listdefault.StaticValue(dflt.(basetypes.ListValue))
		}
		return out, nil
	case schema.TypeSet:
		out := rschema.SetAttribute{ElementType: specType(a.Element), Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: setValidators(a.Validators)}
		out.PlanModifiers = setMods(replace, stable)
		if dflt != nil {
			out.Default = setdefault.StaticValue(dflt.(basetypes.SetValue))
		}
		return out, nil
	case schema.TypeMap:
		out := rschema.MapAttribute{ElementType: specType(a.Element), Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive, WriteOnly: a.WriteOnly,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: mapValidators(a.Validators)}
		out.PlanModifiers = mapMods(replace, stable)
		if dflt != nil {
			out.Default = mapdefault.StaticValue(dflt.(basetypes.MapValue))
		}
		return out, nil
	case schema.TypeObject:
		fields := map[string]attr.Type{}
		for k, f := range a.Fields {
			fields[k] = specType(f)
		}
		out := rschema.ObjectAttribute{AttributeTypes: fields, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive, WriteOnly: a.WriteOnly,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep}
		out.PlanModifiers = objectMods(replace, stable)
		if dflt != nil {
			out.Default = objectdefault.StaticValue(dflt.(basetypes.ObjectValue))
		}
		return out, nil
	case schema.TypeNested:
		nested := map[string]rschema.Attribute{}
		for _, name := range sortedKeys(a.Attributes) {
			na, err := resourceAttribute(a.Attributes[name], false)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			nested[name] = na
		}
		obj := rschema.NestedAttributeObject{Attributes: nested}
		switch a.Nesting {
		case schema.NestingSingle:
			out := rschema.SingleNestedAttribute{Attributes: nested, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep}
			out.PlanModifiers = objectMods(replace, stable)
			if dflt != nil {
				out.Default = objectdefault.StaticValue(dflt.(basetypes.ObjectValue))
			}
			return out, nil
		case schema.NestingList:
			out := rschema.ListNestedAttribute{NestedObject: obj, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: listValidators(a.Validators)}
			out.PlanModifiers = listMods(replace, stable)
			if dflt != nil {
				out.Default = listdefault.StaticValue(dflt.(basetypes.ListValue))
			}
			return out, nil
		case schema.NestingSet:
			out := rschema.SetNestedAttribute{NestedObject: obj, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: setValidators(a.Validators)}
			out.PlanModifiers = setMods(replace, stable)
			if dflt != nil {
				out.Default = setdefault.StaticValue(dflt.(basetypes.SetValue))
			}
			return out, nil
		case schema.NestingMap:
			out := rschema.MapNestedAttribute{NestedObject: obj, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: mapValidators(a.Validators)}
			out.PlanModifiers = mapMods(replace, stable)
			if dflt != nil {
				out.Default = mapdefault.StaticValue(dflt.(basetypes.MapValue))
			}
			return out, nil
		}
	}
	return nil, fmt.Errorf("unsupported attribute type %q", a.Type)
}

func listMods(replace, stable bool) []planmodifier.List {
	var out []planmodifier.List
	if replace {
		out = append(out, listplanmodifier.RequiresReplace())
	}
	if stable {
		out = append(out, listplanmodifier.UseStateForUnknown())
	}
	return out
}

func setMods(replace, stable bool) []planmodifier.Set {
	var out []planmodifier.Set
	if replace {
		out = append(out, setplanmodifier.RequiresReplace())
	}
	if stable {
		out = append(out, setplanmodifier.UseStateForUnknown())
	}
	return out
}

func mapMods(replace, stable bool) []planmodifier.Map {
	var out []planmodifier.Map
	if replace {
		out = append(out, mapplanmodifier.RequiresReplace())
	}
	if stable {
		out = append(out, mapplanmodifier.UseStateForUnknown())
	}
	return out
}

func objectMods(replace, stable bool) []planmodifier.Object {
	var out []planmodifier.Object
	if replace {
		out = append(out, objectplanmodifier.RequiresReplace())
	}
	if stable {
		out = append(out, objectplanmodifier.UseStateForUnknown())
	}
	return out
}

func dataSourceAttribute(a *schema.Attribute) (dschema.Attribute, error) {
	desc, md := attrDocs(a)
	dep := ""
	if a.Deprecation != nil {
		dep = deprecationText(a.Deprecation)
	}
	switch a.Type {
	case schema.TypeString:
		return dschema.StringAttribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: lengthValidators(a.Validators)}, nil
	case schema.TypeBool:
		return dschema.BoolAttribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep}, nil
	case schema.TypeInt64:
		return dschema.Int64Attribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: int64Validators(a.Validators)}, nil
	case schema.TypeNumber:
		return dschema.NumberAttribute{Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep}, nil
	case schema.TypeList:
		return dschema.ListAttribute{ElementType: specType(a.Element), Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: listValidators(a.Validators)}, nil
	case schema.TypeSet:
		return dschema.SetAttribute{ElementType: specType(a.Element), Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: setValidators(a.Validators)}, nil
	case schema.TypeMap:
		return dschema.MapAttribute{ElementType: specType(a.Element), Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: mapValidators(a.Validators)}, nil
	case schema.TypeObject:
		fields := map[string]attr.Type{}
		for k, f := range a.Fields {
			fields[k] = specType(f)
		}
		return dschema.ObjectAttribute{AttributeTypes: fields, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
			Description: desc, MarkdownDescription: md, DeprecationMessage: dep}, nil
	case schema.TypeNested:
		nested := map[string]dschema.Attribute{}
		for _, name := range sortedKeys(a.Attributes) {
			na, err := dataSourceAttribute(a.Attributes[name])
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			nested[name] = na
		}
		obj := dschema.NestedAttributeObject{Attributes: nested}
		switch a.Nesting {
		case schema.NestingSingle:
			return dschema.SingleNestedAttribute{Attributes: nested, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep}, nil
		case schema.NestingList:
			return dschema.ListNestedAttribute{NestedObject: obj, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: listValidators(a.Validators)}, nil
		case schema.NestingSet:
			return dschema.SetNestedAttribute{NestedObject: obj, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: setValidators(a.Validators)}, nil
		case schema.NestingMap:
			return dschema.MapNestedAttribute{NestedObject: obj, Required: a.Required, Optional: a.Optional, Computed: a.Computed, Sensitive: a.Sensitive,
				Description: desc, MarkdownDescription: md, DeprecationMessage: dep, Validators: mapValidators(a.Validators)}, nil
		}
	}
	return nil, fmt.Errorf("unsupported attribute type %q", a.Type)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
