package provider

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var _ datasource.DataSourceWithConfigure = (*workspaceDataSource)(nil)

// NewWorkspaceDataSource returns the phron_workspace data source.
func NewWorkspaceDataSource() datasource.DataSource { return &workspaceDataSource{} }

type workspaceDataSource struct{ clients *Clients }

type workspaceDataModel struct {
	ID          types.String `tfsdk:"id"`
	ExternalRef types.String `tfsdk:"external_ref"`
	Name        types.String `tfsdk:"name"`
	Slug        types.String `tfsdk:"slug"`
	IsDefault   types.Bool   `tfsdk:"is_default"`
	State       types.String `tfsdk:"state"`
	MaxServers  types.Int64  `tfsdk:"max_servers"`
	MaxVCPUs    types.Int64  `tfsdk:"max_vcpus"`
}

func (d *workspaceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workspace"
}

func (d *workspaceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Workspace of the Organization, found by its id or by the external_ref it was created with. " +
			"It is an error when no Workspace, or more than one, has the external_ref.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The Workspace id. Set either id or external_ref.",
				Validators:  []validator.String{stringvalidator.ExactlyOneOf(path.MatchRoot("external_ref"))},
			},
			"external_ref": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The Workspace's external reference, an exact, case-sensitive match. Set either id or external_ref.",
				Validators:  []validator.String{stringvalidator.ExactlyOneOf(path.MatchRoot("id"))},
			},
			"name":       schema.StringAttribute{Computed: true, Description: "The name."},
			"slug":       schema.StringAttribute{Computed: true, Description: "The short lowercase label made from the name."},
			"is_default": schema.BoolAttribute{Computed: true, Description: "True for the Organization's default Workspace."},
			"state":      schema.StringAttribute{Computed: true, Description: "\"active\" or \"suspended\"."},
			"max_servers": schema.Int64Attribute{
				Computed:    true,
				Description: "The most Servers the Workspace may hold; 0 for no limit.",
			},
			"max_vcpus": schema.Int64Attribute{
				Computed:    true,
				Description: "The most vCPUs its Servers may hold together; 0 for no limit.",
			},
		},
	}
}

func (d *workspaceDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

// findWorkspaceByRef returns the one Workspace with the external_ref; an error when none or more than one has it.
func findWorkspaceByRef(ctx context.Context, c *Clients, ref string) (*phronv1.Workspace, error) {
	res, err := c.Workspace.ListWorkspaces(ctx, connect.NewRequest(&phronv1.ListWorkspacesRequest{ExternalRef: ref}))
	if err != nil {
		return nil, err
	}
	switch n := len(res.Msg.GetWorkspaces()); n {
	case 0:
		return nil, fmt.Errorf("no Workspace has external_ref %q", ref)
	case 1:
		return res.Msg.GetWorkspaces()[0], nil
	default:
		return nil, fmt.Errorf("%d Workspaces have external_ref %q; look one up by id", n, ref)
	}
}

func (d *workspaceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m workspaceDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var w *phronv1.Workspace
	if id := m.ID.ValueString(); !m.ID.IsNull() && !m.ID.IsUnknown() {
		found, err := findWorkspace(ctx, d.clients, id)
		if err != nil {
			addErr(&resp.Diagnostics, "Reading the Workspace failed", err)
			return
		}
		if found == nil {
			resp.Diagnostics.AddError("Reading the Workspace failed", fmt.Sprintf("no Workspace has id %q", id))
			return
		}
		w = found
	} else {
		found, err := findWorkspaceByRef(ctx, d.clients, m.ExternalRef.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("external_ref"), "Reading the Workspace failed", err.Error())
			return
		}
		w = found
	}
	m.ID = types.StringValue(w.GetId())
	m.ExternalRef = types.StringNull()
	if ref := w.GetExternalRef(); ref != "" {
		m.ExternalRef = types.StringValue(ref)
	}
	m.Name = types.StringValue(w.GetName())
	m.Slug = types.StringValue(w.GetSlug())
	m.IsDefault = types.BoolValue(w.GetIsDefault())
	m.State = types.StringValue(enumWord("WORKSPACE_STATE_", w.GetState().String()))
	m.MaxServers = types.Int64Value(int64(w.GetMaxServers()))
	m.MaxVCPUs = types.Int64Value(int64(w.GetMaxVcpus()))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
