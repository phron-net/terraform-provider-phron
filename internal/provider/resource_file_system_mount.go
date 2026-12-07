package provider

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                = (*fileSystemMountResource)(nil)
	_ resource.ResourceWithConfigure   = (*fileSystemMountResource)(nil)
	_ resource.ResourceWithImportState = (*fileSystemMountResource)(nil)
)

// fileSystemMountDetachTimeout is how long a destroy waits for the Mount to leave the File System.
var fileSystemMountDetachTimeout = 10 * time.Minute

// NewFileSystemMountResource returns the phron_file_system_mount resource.
func NewFileSystemMountResource() resource.Resource { return &fileSystemMountResource{} }

type fileSystemMountResource struct {
	clients *Clients
}

type fileSystemMountModel struct {
	ID           types.String `tfsdk:"id"`
	FileSystemID types.String `tfsdk:"file_system_id"`
	ServerID     types.String `tfsdk:"server_id"`
	Path         types.String `tfsdk:"path"`
	State        types.String `tfsdk:"state"`
	CreatedAt    types.String `tfsdk:"created_at"`
}

func (r *fileSystemMountResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_file_system_mount"
}

func (r *fileSystemMountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Mount: a Phron File System (`phron_file_system`) attached to one Server at a path. The Server mounts the File System at its next start, " +
			"and Phron installs and keeps running the client that does it. The Server must be in the File System's Workspace and Location, and it must be **stopped** " +
			"to attach and to detach: this provider does not stop a Server for you, so stop it first (in the console, or with the API's `StopServer`), or the apply is refused. " +
			"Attaching the Server also attaches it to the File System's Private Network, which counts against the Server's limit of networks. " +
			"Destroying the Mount takes the Server off that network again, so the File System can then be destroyed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Mount id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"file_system_id": schema.StringAttribute{
				Required:      true,
				Description:   "The File System (`phron_file_system.id`) to mount. Changing it replaces the Mount.",
				PlanModifiers: replace,
			},
			"server_id": schema.StringAttribute{
				Required:      true,
				Description:   "The Server (`phron_server.id`) to mount it on. It must be stopped while the Mount is attached or detached. Changing it replaces the Mount.",
				PlanModifiers: replace,
			},
			"path": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The absolute path in the Server where the File System appears. Empty means `/mnt/<the File System's name>`. Changing it replaces the Mount.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "\"attached\": the Server mounts the File System at its next start. Once it is being detached the Mount is no longer in the state.",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "When the Mount was made (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *fileSystemMountResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	r.clients = c
}

// applyFileSystemMount copies what the API reports into the model.
func applyFileSystemMount(m *fileSystemMountModel, mt *phronv1.Mount) {
	m.ID = types.StringValue(mt.GetId())
	m.FileSystemID = types.StringValue(mt.GetFileSystemId())
	m.ServerID = types.StringValue(mt.GetServerId())
	m.Path = types.StringValue(mt.GetPath())
	m.State = types.StringValue(enumWord("MOUNT_STATE_", mt.GetState().String()))
	if ts := mt.GetCreatedAt(); ts != nil {
		m.CreatedAt = types.StringValue(ts.AsTime().UTC().Format(time.RFC3339))
	} else {
		m.CreatedAt = types.StringValue("")
	}
}

// findFileSystemMount returns the Mount of the File System with the given id, or nil when it is not there.
func (r *fileSystemMountResource) findFileSystemMount(ctx context.Context, fileSystemID, mountID string) (*phronv1.Mount, error) {
	res, err := r.clients.FileSystem.ListMounts(ctx, connect.NewRequest(&phronv1.ListMountsRequest{FileSystemId: fileSystemID}))
	if err != nil {
		return nil, err
	}
	for _, mt := range res.Msg.GetMounts() {
		if mt.GetId() == mountID {
			return mt, nil
		}
	}
	return nil, nil
}

func (r *fileSystemMountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m fileSystemMountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// AttachMount is idempotent for a Server that already holds this File System at this path, so a retry after a
	// lost answer cannot make a second Mount.
	var attached *phronv1.Mount
	err := retryUnavailable(ctx, func() error {
		res, err := r.clients.FileSystem.AttachMount(ctx, connect.NewRequest(&phronv1.AttachMountRequest{
			FileSystemId: m.FileSystemID.ValueString(),
			ServerId:     m.ServerID.ValueString(),
			Path:         m.Path.ValueString(),
		}))
		if err != nil {
			return err
		}
		attached = res.Msg.GetMount()
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Attaching the File System to the Server failed", err)
		return
	}
	applyFileSystemMount(&m, attached)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *fileSystemMountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m fileSystemMountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mt, err := r.findFileSystemMount(ctx, m.FileSystemID.ValueString(), m.ID.ValueString())
	if isNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Mount failed", err)
		return
	}
	// A Mount that is gone, or is being detached, is no longer part of the configuration's state.
	if mt == nil || mt.GetState() == phronv1.MountState_MOUNT_STATE_DETACHING {
		resp.State.RemoveResource(ctx)
		return
	}
	applyFileSystemMount(&m, mt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update has nothing to change in place: every argument replaces the Mount. Terraform should not call it, and it says so
// rather than report a change it did not make.
func (r *fileSystemMountResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Updating a Mount in place is not supported",
		"Every argument of phron_file_system_mount replaces the Mount. Report this as a provider bug.")
}

// Delete detaches the Mount and waits until it has left the File System, then takes the Server off the File System's
// Private Network: the Mount attached the Server to it, the API keeps that until the customer detaches it, and the
// File System cannot be deleted while a Server is on its network. So destroying the Mount, then the File System, is a
// plain destroy. The Server must be stopped (the API refuses otherwise).
func (r *fileSystemMountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m fileSystemMountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, fsID, serverID := m.ID.ValueString(), m.FileSystemID.ValueString(), m.ServerID.ValueString()
	_, err := r.clients.FileSystem.DetachMount(ctx, connect.NewRequest(&phronv1.DetachMountRequest{MountId: id}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Detaching the File System from the Server failed", err)
		return
	}
	err = pollUntil(ctx, "the Mount to leave the File System", fileSystemMountDetachTimeout, func(ctx context.Context) (bool, error) {
		mt, err := r.findFileSystemMount(ctx, fsID, id)
		if isNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return mt == nil, nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Waiting for the Mount to be detached failed", err)
		return
	}
	fs, err := r.clients.FileSystem.GetFileSystem(ctx, connect.NewRequest(&phronv1.GetFileSystemRequest{FileSystemId: fsID}))
	if isNotFound(err) {
		// The File System is gone already, so nothing holds the Server on its network.
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the File System failed", err)
		return
	}
	_, err = r.clients.Server.DetachServerFromPrivateNetwork(ctx, connect.NewRequest(&phronv1.DetachServerFromPrivateNetworkRequest{
		PrivateNetworkId: fs.Msg.GetFileSystem().GetPrivateNetworkId(),
		ServerId:         serverID,
	}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Detaching the Server from the File System's Private Network failed", err)
	}
}

// ImportState imports a Mount by "<file system id>/<mount id>", as in
// `terraform import phron_file_system_mount.x <file system id>/<mount id>`. The Mount is listed under its File System.
func (r *fileSystemMountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	fsID, mountID, ok := strings.Cut(req.ID, "/")
	if !ok || fsID == "" || mountID == "" {
		resp.Diagnostics.AddError("Invalid import ID",
			"Use <file system id>/<mount id>, as in `terraform import phron_file_system_mount.x <file system id>/<mount id>`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("file_system_id"), fsID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), mountID)...)
}
