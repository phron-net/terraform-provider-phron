package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var _ datasource.DataSourceWithConfigure = (*sandboxTemplateDataSource)(nil)

// NewSandboxTemplateDataSource returns the phron_sandbox_template data source: one template, by id.
func NewSandboxTemplateDataSource() datasource.DataSource { return &sandboxTemplateDataSource{} }

type sandboxTemplateDataSource struct{ clients *Clients }

type sandboxTemplateDataModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	Visibility       types.String `tfsdk:"visibility"`
	WorkspaceID      types.String `tfsdk:"workspace_id"`
	Class            types.String `tfsdk:"class"`
	VCPUs            types.Int64  `tfsdk:"vcpus"`
	MemoryGiB        types.Int64  `tfsdk:"memory_gib"`
	DiskGiB          types.Int64  `tfsdk:"disk_gib"`
	IdleTimeoutSecs  types.Int64  `tfsdk:"idle_timeout_seconds"`
	EgressDefault    types.String `tfsdk:"egress_default"`
	PublishedVersion types.Int64  `tfsdk:"published_version"`
	FileSystems      types.Set    `tfsdk:"file_systems"`
	PrivateNetworks  types.Set    `tfsdk:"private_network_ids"`
}

func (d *sandboxTemplateDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox_template"
}

func (d *sandboxTemplateDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "One Phron Sandbox Template, by id: a ready template of Phron, or one of your Workspace's own.",
		Attributes: map[string]schema.Attribute{
			"id":                   schema.StringAttribute{Required: true, Description: "The template's id."},
			"name":                 schema.StringAttribute{Computed: true, Description: "The template's name."},
			"visibility":           schema.StringAttribute{Computed: true, Description: "`ready` for a template of Phron, `workspace` for one of your own."},
			"workspace_id":         schema.StringAttribute{Computed: true, Description: "The Workspace that owns the template; empty for a ready template."},
			"class":                schema.StringAttribute{Computed: true, Description: "`code` or `computer`."},
			"vcpus":                schema.Int64Attribute{Computed: true, Description: "Virtual CPUs of the Sandboxes that start from it."},
			"memory_gib":           schema.Int64Attribute{Computed: true, Description: "Memory in GiB of the Sandboxes that start from it."},
			"disk_gib":             schema.Int64Attribute{Computed: true, Description: "Disk in GiB of the Sandboxes that start from it."},
			"idle_timeout_seconds": schema.Int64Attribute{Computed: true, Description: "Seconds without activity before those Sandboxes are paused."},
			"egress_default":       schema.StringAttribute{Computed: true, Description: "`allow` or `deny`: the default egress action of those Sandboxes."},
			"published_version":    schema.Int64Attribute{Computed: true, Description: "The number of the newest published version; 0 while none is published."},
			"file_systems": schema.SetNestedAttribute{
				Computed:     true,
				Description:  "The Shared File Systems those Sandboxes have, unless a Sandbox says otherwise.",
				NestedObject: schema.NestedAttributeObject{Attributes: fileSystemDataAttributes()},
			},
			"private_network_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Computed:    true,
				Description: "The Private Networks those Sandboxes are attached to, unless a Sandbox says otherwise.",
			},
		},
	}
}

func (d *sandboxTemplateDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *sandboxTemplateDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m sandboxTemplateDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := d.clients.Sandbox.GetSandboxTemplate(ctx, connect.NewRequest(&phronv1.GetSandboxTemplateRequest{TemplateId: m.ID.ValueString()}))
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Sandbox Template failed", err)
		return
	}
	t := res.Msg.GetTemplate()
	m.Name = types.StringValue(t.GetName())
	m.Visibility = types.StringValue(enumWord("SANDBOX_TEMPLATE_VISIBILITY_", t.GetVisibility().String()))
	m.WorkspaceID = types.StringValue(t.GetWorkspaceId())
	m.Class = types.StringValue(enumWord("SANDBOX_CLASS_", t.GetClass().String()))
	m.VCPUs = types.Int64Value(int64(t.GetDefaultSize().GetVcpus()))
	m.MemoryGiB = types.Int64Value(int64(t.GetDefaultSize().GetMemoryGib()))
	m.DiskGiB = types.Int64Value(int64(t.GetDefaultSize().GetDiskGib()))
	m.IdleTimeoutSecs = types.Int64Value(int64(t.GetDefaultIdleTimeoutSeconds()))
	m.EgressDefault = types.StringValue(egressDefaultWord(t))
	m.PublishedVersion = types.Int64Value(int64(t.GetPublishedVersion()))
	m.FileSystems = fileSystemsValue(ctx, types.SetNull(fileSystemType), t.GetFileSystems(), &resp.Diagnostics)
	m.PrivateNetworks = stringSet(t.GetPrivateNetworkIds())
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
