package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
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

// validMountPath reports whether a mount path is one the API keeps as it is written: absolute, of letters, digits and
// . _ - /, at most 200 characters, with no spaces around it and no trailing slash (the API trims the last two).
func validMountPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || p != strings.TrimSpace(p) || len(p) > 200 {
		return false
	}
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' || c == '/') {
			return false
		}
	}
	return true
}

// mountPathValidator rejects a path validMountPath refuses.
type mountPathValidator struct{}

func (mountPathValidator) Description(context.Context) string {
	return "an absolute path of letters, digits and . _ - / (at most 200 characters), with no trailing slash"
}

func (v mountPathValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (mountPathValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if p := req.ConfigValue.ValueString(); !validMountPath(p) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid path",
			fmt.Sprintf("path is %q. It must be an absolute path of letters, digits and . _ - / with no spaces around it and no trailing slash, such as /srv/shared. Leave path out for the default /mnt/<name>.", p))
	}
}

func (r *fileSystemMountResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_file_system_mount"
}

func (r *fileSystemMountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Mount: a Phron Shared File System (`phron_file_system`) attached to one Server at a path. The Server mounts the Shared File System at its next start, " +
			"and Phron installs and keeps running the client that does it. The Server must be in the Shared File System's Workspace and Location, and it must be **stopped** " +
			"to attach and to detach: this provider does not stop a Server for you, so stop it first (in the console, or with the API's `StopServer`), or the apply is refused. " +
			"Attaching the Server also attaches it to the Shared File System's Private Network, which counts against the Server's limit of networks. " +
			"Destroying the Mount takes the Server off that network again, so the Shared File System can then be destroyed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Mount id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"file_system_id": schema.StringAttribute{
				Required:      true,
				Description:   "The Shared File System (`phron_file_system.id`) to mount. Changing it replaces the Mount.",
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
				Description:   "The absolute path in the Server where the Shared File System appears, such as `/srv/shared`. Leave it out for `/mnt/<the Shared File System's name>`. Changing it replaces the Mount.",
				Validators:    []validator.String{mountPathValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "\"attached\": the Server mounts the Shared File System at its next start. Once it is being detached the Mount is no longer in the state.",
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
	configureResource(req, resp, &r.clients)
}

// applyFileSystemMount copies what the API reports into the model.
func applyFileSystemMount(m *fileSystemMountModel, mt *phronv1.Mount) {
	m.ID = types.StringValue(mt.GetId())
	m.FileSystemID = types.StringValue(mt.GetFileSystemId())
	m.ServerID = types.StringValue(mt.GetServerId())
	m.Path = types.StringValue(mt.GetPath())
	m.State = types.StringValue(enumWord("MOUNT_STATE_", mt.GetState().String()))
	m.CreatedAt = types.StringValue(rfc3339(mt.GetCreatedAt()))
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

// doCreate attaches the File System to the Server. AttachMount is idempotent for a Server that already holds this
// File System at this path, so a retry after a lost answer cannot make a second Mount.
func (r *fileSystemMountResource) doCreate(ctx context.Context, m *fileSystemMountModel) error {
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
		return err
	}
	applyFileSystemMount(m, attached)
	return nil
}

func (r *fileSystemMountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m fileSystemMountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doCreate(ctx, &m); err != nil {
		addErr(&resp.Diagnostics, "Attaching the Shared File System to the Server failed", err)
		return
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

// doRead refreshes the model from the API. gone is true when the Mount is no longer there, or is being detached.
func (r *fileSystemMountResource) doRead(ctx context.Context, m *fileSystemMountModel) (gone bool, err error) {
	mt, err := r.findFileSystemMount(ctx, m.FileSystemID.ValueString(), m.ID.ValueString())
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if mt == nil || mt.GetState() == phronv1.MountState_MOUNT_STATE_DETACHING {
		return true, nil
	}
	applyFileSystemMount(m, mt)
	return false, nil
}

func (r *fileSystemMountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m fileSystemMountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Mount failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update has nothing to change in place: every argument replaces the Mount. Terraform should not call it, and it says so
// rather than report a change it did not make.
func (r *fileSystemMountResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Updating a Mount in place is not supported",
		"Every argument of phron_file_system_mount replaces the Mount. Report this as a provider bug.")
}

// doDelete detaches the Mount and waits until it has left the File System. Then it takes the Server off the File
// System's Private Network: the Mount attached the Server to it, the API keeps that until the customer detaches it,
// and the File System cannot be deleted while a Server is on its network. So destroying the Mount, then the File
// System, is a plain destroy. The Server must be stopped (the API refuses otherwise).
func (r *fileSystemMountResource) doDelete(ctx context.Context, m *fileSystemMountModel) error {
	id, fsID, serverID := m.ID.ValueString(), m.FileSystemID.ValueString(), m.ServerID.ValueString()
	err := deleteUntilGone(ctx, "the Mount to leave the Shared File System", fileSystemMountDetachTimeout,
		func(ctx context.Context) error {
			_, err := r.clients.FileSystem.DetachMount(ctx, connect.NewRequest(&phronv1.DetachMountRequest{MountId: id}))
			return err
		},
		func(ctx context.Context) (*phronv1.Mount, error) {
			mt, err := r.findFileSystemMount(ctx, fsID, id)
			if err == nil && mt == nil {
				return nil, errNotFound("mount " + id)
			}
			return mt, err
		},
		func(*phronv1.Mount) (bool, error) { return false, nil })
	if err != nil {
		return err
	}
	fs, err := getFileSystem(ctx, r.clients, fsID)
	if isNotFound(err) {
		// The File System is gone already, so nothing holds the Server on its network.
		return nil
	}
	if err != nil {
		return err
	}
	_, err = r.clients.Server.DetachServerFromPrivateNetwork(ctx, connect.NewRequest(&phronv1.DetachServerFromPrivateNetworkRequest{
		PrivateNetworkId: fs.GetPrivateNetworkId(),
		ServerId:         serverID,
	}))
	if isNotFound(err) {
		return nil
	}
	return err
}

func (r *fileSystemMountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m fileSystemMountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doDelete(ctx, &m); err != nil {
		addErr(&resp.Diagnostics, "Removing the Mount failed", err)
	}
}

// parseMountImportID splits the import id "<file system id>/<mount id>".
func parseMountImportID(id string) (fileSystemID, mountID string, err error) {
	fsID, mountID, ok := strings.Cut(id, "/")
	if !ok || fsID == "" || mountID == "" {
		return "", "", fmt.Errorf("use <file system id>/<mount id>")
	}
	return fsID, mountID, nil
}

// ImportState imports a Mount by "<file system id>/<mount id>", as in
// `terraform import phron_file_system_mount.x <file system id>/<mount id>`. The Mount is listed under its File System.
func (r *fileSystemMountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	fsID, mountID, err := parseMountImportID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("%s, as in `terraform import phron_file_system_mount.x <file system id>/<mount id>`.", err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("file_system_id"), fsID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), mountID)...)
}
