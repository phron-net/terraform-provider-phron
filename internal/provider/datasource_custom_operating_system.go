package provider

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// customOSItem is one Custom Operating System as the data sources show it.
type customOSItem struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	Description      types.String `tfsdk:"description"`
	WorkspaceID      types.String `tfsdk:"workspace_id"`
	Location         types.String `tfsdk:"location"`
	Kind             types.String `tfsdk:"kind"`
	Firmware         types.String `tfsdk:"firmware"`
	TPM              types.Bool   `tfsdk:"tpm"`
	CloudInit        types.Bool   `tfsdk:"cloud_init"`
	LoginUser        types.String `tfsdk:"login_user"`
	DiskBackup       types.Object `tfsdk:"disk_backup"`
	BucketObject     types.Object `tfsdk:"bucket_object"`
	URL              types.Object `tfsdk:"url"`
	SourceCustomOSID types.String `tfsdk:"source_custom_operating_system_id"`
	State            types.String `tfsdk:"state"`
	FailureReason    types.String `tfsdk:"failure_reason"`
	SizeBytes        types.Int64  `tfsdk:"size_bytes"`
	MinDiskGiB       types.Int64  `tfsdk:"min_disk_gib"`
	CreatedAt        types.String `tfsdk:"created_at"`
}

func customOSItemFrom(c *phronv1.CustomOperatingSystem) customOSItem {
	// applyCustomOS fills the same fields for the resource; reuse it.
	m := customOSModel{}
	applyCustomOS(&m, c, true)
	return customOSItem{
		ID: m.ID, Name: m.Name, Description: m.Description, WorkspaceID: m.WorkspaceID, Location: m.Location,
		Kind: m.Kind, Firmware: m.Firmware, TPM: m.TPM,
		CloudInit: m.CloudInit, LoginUser: m.LoginUser, DiskBackup: m.DiskBackup, BucketObject: m.BucketObject, URL: m.URL,
		SourceCustomOSID: m.SourceCustomOSID, State: m.State, FailureReason: m.FailureReason,
		SizeBytes: m.SizeBytes, MinDiskGiB: m.MinDiskGiB, CreatedAt: types.StringValue(createdAtWord(c)),
	}
}

func createdAtWord(c *phronv1.CustomOperatingSystem) string {
	if ts := c.GetCreatedAt(); ts != nil {
		return ts.AsTime().UTC().Format(time.RFC3339)
	}
	return ""
}

// customOSComputedAttrs are the attributes both data sources report.
func customOSComputedAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"description":    schema.StringAttribute{Computed: true, Description: "The description."},
		"location":       schema.StringAttribute{Computed: true, Description: "The Location id it is stored in."},
		"firmware":       schema.StringAttribute{Computed: true, Description: "The firmware a Server created from it boots with: \"bios\", \"uefi\" or \"uefi_secure\"."},
		"tpm":            schema.BoolAttribute{Computed: true, Description: "Whether a Server created from it has a virtual TPM 2.0."},
		"cloud_init":     schema.BoolAttribute{Computed: true, Description: "Whether the system runs cloud-init."},
		"login_user":     schema.StringAttribute{Computed: true, Description: "The user the SSH keys are installed for when cloud_init is true."},
		"state":          schema.StringAttribute{Computed: true, Description: "\"importing\", \"ready\" or \"failed\"."},
		"failure_reason": schema.StringAttribute{Computed: true, Description: "Why the import failed; empty unless the state is \"failed\"."},
		"size_bytes":     schema.Int64Attribute{Computed: true, Description: "The disk's size in bytes; zero until the import knows it."},
		"min_disk_gib":   schema.Int64Attribute{Computed: true, Description: "The smallest disk, in GiB, a Server created from it can have."},
		"created_at":     schema.StringAttribute{Computed: true, Description: "When it was created (RFC 3339, UTC)."},
		"disk_backup": schema.SingleNestedAttribute{
			Computed:    true,
			Description: "The source, when it is an on-demand disk backup.",
			Attributes: map[string]schema.Attribute{
				"server_id":      schema.StringAttribute{Computed: true, Description: "The Server the disk backup was taken of."},
				"disk_backup_id": schema.StringAttribute{Computed: true, Description: "The disk backup id."},
			},
		},
		"bucket_object": schema.SingleNestedAttribute{
			Computed:    true,
			Description: "The source, when it is an object in a bucket.",
			Attributes: map[string]schema.Attribute{
				"bucket":     schema.StringAttribute{Computed: true, Description: "The bucket's name."},
				"object_key": schema.StringAttribute{Computed: true, Description: "The object's key."},
			},
		},
		"url": schema.SingleNestedAttribute{
			Computed:    true,
			Description: "The source, when it is a file downloaded from an https URL.",
			Attributes: map[string]schema.Attribute{
				"https_url": schema.StringAttribute{Computed: true, Description: "The address, without its query string or fragment."},
				"sha256":    schema.StringAttribute{Computed: true, Description: "The SHA-256 the file had to have, when one was set."},
			},
		},
		"source_custom_operating_system_id": schema.StringAttribute{Computed: true, Description: "The source, when it is a copy of another Custom Operating System."},
	}
}

// ---- phron_custom_operating_system ----

var _ datasource.DataSourceWithConfigure = (*customOSDataSource)(nil)
var _ datasource.DataSourceWithValidateConfig = (*customOSDataSource)(nil)

// NewCustomOperatingSystemDataSource returns the phron_custom_operating_system data source.
func NewCustomOperatingSystemDataSource() datasource.DataSource { return &customOSDataSource{} }

type customOSDataSource struct{ clients *Clients }

func (d *customOSDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_operating_system"
}

func (d *customOSDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := customOSComputedAttrs()
	attrs["id"] = schema.StringAttribute{Optional: true, Computed: true, Description: "The Custom Operating System id. Set either id, or name (with workspace_id)."}
	attrs["name"] = schema.StringAttribute{Optional: true, Computed: true, Description: "Find it by this exact name, within workspace_id (or the whole Organization when that is empty). It is an error when no Custom Operating System, or more than one, has the name."}
	attrs["kind"] = schema.StringAttribute{Optional: true, Computed: true, Description: "\"disk\" or \"install_media\". With name: only this kind is searched (empty means \"disk\"; ask for \"install_media\" to find an installer image by name). With id: it is the kind found."}
	attrs["workspace_id"] = schema.StringAttribute{Optional: true, Computed: true, Description: "With name: only this Workspace's. Empty means every Workspace of the Organization."}
	resp.Schema = schema.Schema{
		Description: "One Custom Operating System, by id or by name.",
		Attributes:  attrs,
	}
}

func (d *customOSDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var id, name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() || id.IsUnknown() || name.IsUnknown() {
		return
	}
	if id.IsNull() == name.IsNull() {
		resp.Diagnostics.AddError("Set either id or name", "Exactly one of id and name is required.")
	}
}

func (d *customOSDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *customOSDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg customOSItem
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found *phronv1.CustomOperatingSystem
	if !cfg.ID.IsNull() {
		res, err := d.clients.Server.GetCustomOperatingSystem(ctx, connect.NewRequest(&phronv1.GetCustomOperatingSystemRequest{CustomOperatingSystemId: cfg.ID.ValueString()}))
		if err != nil {
			addErr(&resp.Diagnostics, "Reading the Custom Operating System failed", err)
			return
		}
		found = res.Msg.GetCustomOperatingSystem()
	} else {
		res, err := d.clients.Server.ListCustomOperatingSystems(ctx, connect.NewRequest(&phronv1.ListCustomOperatingSystemsRequest{WorkspaceId: cfg.WorkspaceID.ValueString(), Kind: customOSKindToProto(cfg.Kind.ValueString())}))
		if err != nil {
			addErr(&resp.Diagnostics, "Listing Custom Operating Systems failed", err)
			return
		}
		var matches []*phronv1.CustomOperatingSystem
		for _, c := range res.Msg.GetCustomOperatingSystems() {
			if c.GetName() == cfg.Name.ValueString() {
				matches = append(matches, c)
			}
		}
		switch len(matches) {
		case 0:
			resp.Diagnostics.AddError("Custom Operating System not found", fmt.Sprintf("No Custom Operating System is named %q.", cfg.Name.ValueString()))
			return
		case 1:
			found = matches[0]
		default:
			resp.Diagnostics.AddError("More than one Custom Operating System has that name",
				fmt.Sprintf("%d Custom Operating Systems are named %q; set workspace_id, or look it up by id.", len(matches), cfg.Name.ValueString()))
			return
		}
	}
	out := customOSItemFrom(found)
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}

// ---- phron_custom_operating_systems ----

var _ datasource.DataSourceWithConfigure = (*customOSesDataSource)(nil)

// NewCustomOperatingSystemsDataSource returns the phron_custom_operating_systems data source.
func NewCustomOperatingSystemsDataSource() datasource.DataSource { return &customOSesDataSource{} }

type customOSesDataSource struct{ clients *Clients }

type customOSesModel struct {
	ID                     types.String   `tfsdk:"id"`
	WorkspaceID            types.String   `tfsdk:"workspace_id"`
	Kind                   types.String   `tfsdk:"kind"`
	CustomOperatingSystems []customOSItem `tfsdk:"custom_operating_systems"`
}

func (d *customOSesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_operating_systems"
}

func (d *customOSesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	item := customOSComputedAttrs()
	item["id"] = schema.StringAttribute{Computed: true, Description: "The Custom Operating System id, as phron_server takes it in `custom_operating_system_id`."}
	item["name"] = schema.StringAttribute{Computed: true, Description: "The name."}
	item["workspace_id"] = schema.StringAttribute{Computed: true, Description: "The Workspace it belongs to."}
	item["kind"] = schema.StringAttribute{Computed: true, Description: "\"disk\" or \"install_media\"."}
	resp.Schema = schema.Schema{
		Description: "The Custom Operating Systems of the Organization, newest first.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, Description: "The Workspace id listed, or \"custom_operating_systems\" for every Workspace."},
			"workspace_id": schema.StringAttribute{Optional: true, Description: "Only this Workspace's; empty means every Workspace of the Organization."},
			"kind":         schema.StringAttribute{Optional: true, Description: "Only this kind: \"disk\" or \"install_media\". Empty lists disks only."},
			"custom_operating_systems": schema.ListNestedAttribute{
				Computed:     true,
				Description:  "The Custom Operating Systems.",
				NestedObject: schema.NestedAttributeObject{Attributes: item},
			},
		},
	}
}

func (d *customOSesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *customOSesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m customOSesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := d.clients.Server.ListCustomOperatingSystems(ctx, connect.NewRequest(&phronv1.ListCustomOperatingSystemsRequest{WorkspaceId: m.WorkspaceID.ValueString(), Kind: customOSKindToProto(m.Kind.ValueString())}))
	if err != nil {
		addErr(&resp.Diagnostics, "Listing Custom Operating Systems failed", err)
		return
	}
	m.ID = types.StringValue("custom_operating_systems")
	if m.WorkspaceID.ValueString() != "" {
		m.ID = m.WorkspaceID
	}
	m.CustomOperatingSystems = []customOSItem{}
	for _, c := range res.Msg.GetCustomOperatingSystems() {
		m.CustomOperatingSystems = append(m.CustomOperatingSystems, customOSItemFrom(c))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
