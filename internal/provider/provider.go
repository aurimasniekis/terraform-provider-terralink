// Package provider implements the TerraLink Terraform provider on the
// Terraform Plugin Framework. Resource and data source types are generated
// from a frozen snapshot of Link definitions that is built before the
// provider starts serving; nothing in this package can change that set.
package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	pschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/client"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// DefaultOperationTimeout bounds waiting for asynchronous operations.
const DefaultOperationTimeout = 20 * time.Minute

// DefaultAddress is the provider's source address on the public Terraform
// Registry. Builds for other registries can override it (see main.go).
const DefaultAddress = "registry.terraform.io/aurimasniekis/terralink"

// Provider is the TerraLink provider.
type Provider struct {
	version string
	address string
	snap    *snapshot.Snapshot
	initErr error

	resources   []*resourceType
	dataSources []*dataSourceType
}

var _ provider.Provider = (*Provider)(nil)

// New builds the provider from a frozen snapshot. When initErr is non-nil
// (snapshot loading failed) or any definition cannot be converted, the
// provider advertises no Link types at all and reports the error from
// GetProviderSchema, so Terraform never sees a partial schema set.
func New(version, address string, snap *snapshot.Snapshot, initErr error) *Provider {
	if address == "" {
		address = DefaultAddress
	}
	p := &Provider{version: version, address: address, snap: snap, initErr: initErr}
	if p.snap == nil {
		p.snap = snapshot.Empty()
		if p.initErr == nil {
			p.initErr = errors.New("no Link snapshot was loaded")
		}
	}
	if p.initErr != nil {
		return p
	}
	res, ds, err := buildTypes(p.snap, address)
	if err != nil {
		p.initErr = err
		return p
	}
	p.resources, p.dataSources = res, ds
	return p
}

// Factory returns a function suitable for providerserver.
func (p *Provider) Factory() func() provider.Provider {
	return func() provider.Provider { return p }
}

// Metadata implements provider.Provider.
func (p *Provider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = p.snap.Prefix()
	resp.Version = p.version
}

const providerDescription = "TerraLink exposes resources and data sources defined by Links: service integrations that publish a declarative schema and implement the TerraLink protocol. " +
	"The available types come from terralink.hcl in the working directory (or TERRALINK_CONFIG) and are frozen when the provider starts. " +
	"Each provider configuration targets exactly one Link; use aliases for several Links or several servers of the same Link."

// Schema implements provider.Provider.
func (p *Provider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = pschema.Schema{
		Description:         providerDescription,
		MarkdownDescription: providerDescription,
		Attributes: map[string]pschema.Attribute{
			"link": pschema.StringAttribute{
				Optional:    true,
				Description: "Id of the Link (as declared in terralink.hcl) this provider configuration talks to. Optional when terralink.hcl declares exactly one Link.",
			},
			"endpoint": pschema.StringAttribute{
				Optional:    true,
				Description: "Base URL of the Link gateway, for example https://foo.example.com. Required whenever resources use this configuration. Plain http:// is only accepted for loopback addresses.",
			},
			"headers": pschema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Sensitive:   true,
				Description: "HTTP headers sent with every runtime request, typically credentials such as Authorization. How the gateway authenticates is up to the Link; TerraLink only forwards these headers to the endpoint and never follows redirects.",
			},
			"timeout": pschema.StringAttribute{
				Optional:    true,
				Description: "Per-request timeout as a Go duration (default 30s).",
			},
			"operation_timeout": pschema.StringAttribute{
				Optional:    true,
				Description: "How long to wait for asynchronous Link operations to finish, as a Go duration (default 20m). If an operation outlives it, TerraLink records what it knows in state and resumes waiting on the next refresh.",
			},
			"max_retries": pschema.Int64Attribute{
				Optional:    true,
				Description: "Retries for transient failures of safe operations (default 3). Non-idempotent creates are only retried when the request provably did not reach the gateway.",
			},
			"ca_pem": pschema.StringAttribute{
				Optional:    true,
				Description: "Additional PEM-encoded CA certificates trusted for the endpoint.",
			},
			"tls_server_name": pschema.StringAttribute{
				Optional:    true,
				Description: "Overrides the TLS server name used to verify the endpoint certificate.",
			},
		},
	}
	if p.initErr != nil {
		resp.Diagnostics.AddError("TerraLink could not load Link definitions",
			p.initErr.Error()+"\n\nNo Link resource types are available until this is fixed. Definitions are declared in terralink.hcl; see the TerraLink troubleshooting guide.")
		return
	}
	for _, w := range p.snap.Warnings() {
		resp.Diagnostics.AddWarning("TerraLink: "+w.Summary, w.Detail)
	}
}

type providerModel struct {
	Link          types.String `tfsdk:"link"`
	Endpoint      types.String `tfsdk:"endpoint"`
	Headers       types.Map    `tfsdk:"headers"`
	Timeout       types.String `tfsdk:"timeout"`
	MaxRetries    types.Int64  `tfsdk:"max_retries"`
	OpTimeout     types.String `tfsdk:"operation_timeout"`
	CAPEM         types.String `tfsdk:"ca_pem"`
	TLSServerName types.String `tfsdk:"tls_server_name"`
}

// instance is the configured state of one provider configuration (alias).
type instance struct {
	linkID string
	client *client.Client
	// opTimeout bounds waiting for asynchronous operations.
	opTimeout time.Duration
	// unknown is set when the configuration depends on values not known
	// yet; operations that need the gateway then fail with guidance.
	unknown bool
}

// Configure implements provider.Provider.
func (p *Provider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	if p.initErr != nil {
		return
	}
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ids := p.snap.LinkIDs()
	linkID := m.Link.ValueString()
	switch {
	case m.Link.IsUnknown():
		resp.Diagnostics.AddAttributeError(path.Root("link"), "Unknown link", "The link attribute must be known when the provider is configured; use a literal Link id.")
		return
	case linkID == "" && len(ids) == 1:
		linkID = ids[0]
	case linkID == "" && len(ids) == 0:
		resp.Diagnostics.AddError("No Links declared", "terralink.hcl declares no Links (or was not found), so this provider configuration has nothing to talk to.")
		return
	case linkID == "":
		resp.Diagnostics.AddAttributeError(path.Root("link"), "Missing link",
			fmt.Sprintf("terralink.hcl declares several Links (%s). Set link in this provider block and use one provider alias per Link.", strings.Join(ids, ", ")))
		return
	}
	l, ok := p.snap.Link(linkID)
	if !ok {
		resp.Diagnostics.AddAttributeError(path.Root("link"), "Unknown link",
			fmt.Sprintf("Link %q is not declared in terralink.hcl. Declared Links: %s.", linkID, strings.Join(ids, ", ")))
		return
	}
	inst := &instance{linkID: linkID}
	resp.ResourceData, resp.DataSourceData = inst, inst

	if m.Endpoint.IsUnknown() || m.Headers.IsUnknown() || m.CAPEM.IsUnknown() || m.Timeout.IsUnknown() {
		inst.unknown = true
		return
	}
	if m.Endpoint.IsNull() || m.Endpoint.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Missing endpoint",
			fmt.Sprintf("Set endpoint to the base URL of the %s gateway in this provider block.", l.Name()))
		return
	}
	headers := map[string]string{}
	if !m.Headers.IsNull() {
		resp.Diagnostics.Append(m.Headers.ElementsAs(ctx, &headers, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	timeout := client.DefaultTimeout
	if v := m.Timeout.ValueString(); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			resp.Diagnostics.AddAttributeError(path.Root("timeout"), "Invalid timeout", "timeout must be a positive Go duration such as 30s or 2m.")
			return
		}
		timeout = d
	}
	opTimeout := DefaultOperationTimeout
	if v := m.OpTimeout.ValueString(); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			resp.Diagnostics.AddAttributeError(path.Root("operation_timeout"), "Invalid operation_timeout", "operation_timeout must be a positive Go duration such as 20m or 1h.")
			return
		}
		opTimeout = d
	}
	retries := client.DefaultMaxRetries
	if !m.MaxRetries.IsNull() && !m.MaxRetries.IsUnknown() {
		retries = int(m.MaxRetries.ValueInt64())
		if retries < 0 || retries > 10 {
			resp.Diagnostics.AddAttributeError(path.Root("max_retries"), "Invalid max_retries", "max_retries must be between 0 and 10.")
			return
		}
	}
	c, err := client.New(client.Options{
		Endpoint:      m.Endpoint.ValueString(),
		Headers:       headers,
		Timeout:       timeout,
		MaxRetries:    retries,
		CAPEM:         m.CAPEM.ValueString(),
		TLSServerName: m.TLSServerName.ValueString(),
		UserAgent:     fmt.Sprintf("terraform-provider-terralink/%s terraform/%s", p.version, req.TerraformVersion),
		Contract:      protocol.Contract{Link: l.ID(), Version: l.Version(), Digest: l.Digest()},
	})
	if err != nil {
		resp.Diagnostics.AddError("Invalid TerraLink provider configuration", err.Error())
		return
	}
	ctx = tflog.SetField(ctx, "terralink_link", l.ID())
	if _, err := c.Handshake(ctx); err != nil {
		addClientError(&resp.Diagnostics, path.Empty(), fmt.Sprintf("Cannot use %s at %s", l.Name(), c.Endpoint()), err, l, nil)
		return
	}
	tflog.Info(ctx, "TerraLink provider configured", map[string]any{
		"terralink_link_version": l.Version(), "terralink_contract": l.Digest(), "terralink_endpoint": c.Endpoint(),
	})
	inst.client = c
	inst.opTimeout = opTimeout
}

// Resources implements provider.Provider.
func (p *Provider) Resources(context.Context) []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(p.resources))
	for _, rt := range p.resources {
		if rt.hasIdentity {
			out = append(out, func() resource.Resource { return identityResource{&linkResource{rt: rt}} })
			continue
		}
		out = append(out, func() resource.Resource { return &linkResource{rt: rt} })
	}
	return out
}

// DataSources implements provider.Provider.
func (p *Provider) DataSources(context.Context) []func() datasource.DataSource {
	out := make([]func() datasource.DataSource, 0, len(p.dataSources))
	for _, dt := range p.dataSources {
		out = append(out, func() datasource.DataSource { return &linkDataSource{dt: dt} })
	}
	return out
}

// buildTypes converts every definition up front; any failure rejects the
// whole snapshot.
func buildTypes(snap *snapshot.Snapshot, address string) ([]*resourceType, []*dataSourceType, error) {
	var res []*resourceType
	var dss []*dataSourceType
	for _, id := range snap.LinkIDs() {
		l, _ := snap.Link(id)
		doc := l.Document()
		for _, typeID := range l.ResourceTypes() {
			def := doc.Resources[typeID]
			fw, err := buildResourceSchema(l.Name(), def)
			if err != nil {
				return nil, nil, fmt.Errorf("link %q resource %q: %w", id, typeID, err)
			}
			rt := &resourceType{
				link: l, typeID: typeID, typeName: snap.TypeName(id, typeID), def: def, fw: fw,
				tfType: fw.Type().TerraformType(context.Background()), address: address,
				keepPrior: schema.KeepPriorOrder(def.Attributes),
			}
			rt.identitySchema, rt.identityType, rt.hasIdentity = buildIdentity(def)
			res = append(res, rt)
		}
		for _, typeID := range l.DataSourceTypes() {
			def := doc.DataSources[typeID]
			fw, err := buildDataSourceSchema(l.Name(), def)
			if err != nil {
				return nil, nil, fmt.Errorf("link %q data source %q: %w", id, typeID, err)
			}
			dss = append(dss, &dataSourceType{
				link: l, typeID: typeID, typeName: snap.TypeName(id, typeID), def: def, fw: fw,
				tfType: fw.Type().TerraformType(context.Background()),
			})
		}
	}
	return res, dss, nil
}
