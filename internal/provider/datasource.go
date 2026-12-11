package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// dataSourceType is the immutable, prebuilt definition of one data source.
type dataSourceType struct {
	link     *snapshot.Link
	typeID   string
	typeName string
	def      *schema.DataSource
	fw       dschema.Schema
	tfType   tftypes.Type
}

type linkDataSource struct {
	dt   *dataSourceType
	inst *instance
}

var _ datasource.DataSourceWithConfigure = (*linkDataSource)(nil)

func (d *linkDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = d.dt.typeName
}

func (d *linkDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = d.dt.fw
}

func (d *linkDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	inst, ok := req.ProviderData.(*instance)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("got %T", req.ProviderData))
		return
	}
	if inst.linkID != d.dt.link.ID() {
		resp.Diagnostics.AddError("Data source uses a provider configuration for another Link",
			fmt.Sprintf("%s belongs to %s (link %q), but its provider configuration is set up for link %q. Select a provider configuration with link = %q using the provider meta-argument.",
				d.dt.typeName, d.dt.link.Name(), d.dt.link.ID(), inst.linkID, d.dt.link.ID()))
		return
	}
	d.inst = inst
}

func (d *linkDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	ctx = tflog.SetField(tflog.SetField(ctx, "terralink_link", d.dt.link.ID()), "terralink_type", d.dt.typeName)
	r := &linkResource{rt: &resourceType{link: d.dt.link, typeName: d.dt.typeName}, inst: d.inst}
	if !r.ready(&resp.Diagnostics) {
		return
	}
	cfg, unknown, err := toWire(req.Config.Raw, nil)
	if err != nil {
		resp.Diagnostics.AddError("Internal error encoding "+d.dt.typeName, err.Error())
		return
	}
	out, err := d.inst.client.DataSource(ctx, "read "+d.dt.typeName, d.dt.typeID, &protocol.DataSourceRequest{Config: cfg, UnknownPaths: unknown})
	if err != nil {
		addClientError(&resp.Diagnostics, path.Empty(), "Failed to read "+d.dt.typeName, err, d.dt.link, d.dt.def.Attributes)
		return
	}
	v, err := fromWire(out.State, d.dt.tfType)
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("%s returned state that does not match its contract", d.dt.link.Name()),
			fmt.Sprintf("The response for %s does not conform to %s version %s (%s): %v", d.dt.typeName, d.dt.link.Name(), d.dt.link.Version(), d.dt.link.Digest(), err))
		return
	}
	if err := checkDataSourceConsistent(d.dt.def, req.Config.Raw, v); err != nil {
		summary := fmt.Sprintf("%s changed a configured value", d.dt.link.Name())
		detail := fmt.Sprintf("Reading %s: %v. This is a bug in the Link gateway.", d.dt.typeName, err)
		var inc *inconsistency
		if errors.As(err, &inc) {
			detail = fmt.Sprintf("Reading %s, the gateway changed a configured value at %s: %s. This is a bug in the Link gateway.\n\nError code: contract_violation",
				d.dt.typeName, inc.safePointer(d.dt.def.Attributes), inc.describe(d.dt.def.Attributes))
			if p, ok := pointerToPath(path.Empty(), d.dt.def.Attributes, inc.Pointer); ok {
				resp.Diagnostics.AddAttributeError(p, summary, detail)
				return
			}
		}
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	resp.State.Raw = v
}

// checkDataSourceConsistent verifies configured inputs are returned
// unchanged; null computed attributes are outputs and may take any value.
func checkDataSourceConsistent(def *schema.DataSource, config, state tftypes.Value) error {
	for _, name := range sortedKeys(def.Attributes) {
		cv, ok1 := getAttr(config, name)
		sv, ok2 := getAttr(state, name)
		if !ok1 || !ok2 {
			continue
		}
		if cv.IsNull() && def.Attributes[name].Computed {
			continue
		}
		if err := checkConsistent(cv, sv, "/"+escapePointer(name)); err != nil {
			return err
		}
	}
	return nil
}
