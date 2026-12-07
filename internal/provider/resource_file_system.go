package provider

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.Resource                = (*fileSystemResource)(nil)
	_ resource.ResourceWithConfigure   = (*fileSystemResource)(nil)
	_ resource.ResourceWithImportState = (*fileSystemResource)(nil)
)

// Waits of the File System resource. A create builds the cluster behind it (its masters, its workers and the first
// Mount of the bucket), which takes minutes; a delete removes that cluster.
var (
	fileSystemCreateTimeout = 45 * time.Minute
	fileSystemResizeTimeout = 30 * time.Minute
	fileSystemDeleteTimeout = 30 * time.Minute
)

// NewFileSystemResource returns the phron_file_system resource.
func NewFileSystemResource() resource.Resource { return &fileSystemResource{} }

type fileSystemResource struct {
	clients *Clients
}

type fileSystemModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	WorkspaceID      types.String `tfsdk:"workspace_id"`
	Location         types.String `tfsdk:"location"`
	Bucket           types.String `tfsdk:"bucket"`
	CacheSizeGiB     types.Int64  `tfsdk:"cache_size_gib"`
	State            types.String `tfsdk:"state"`
	StateReason      types.String `tfsdk:"state_reason"`
	PrivateNetworkID types.String `tfsdk:"private_network_id"`
	StorageKeyID     types.String `tfsdk:"storage_key_id"`
	Currency         types.String `tfsdk:"currency"`
	HourlyPrice      types.String `tfsdk:"hourly_price"`
	CreatedAt        types.String `tfsdk:"created_at"`
}

// cacheSizeValidator accepts the cache sizes the platform sells: 50 to 2040 GiB in steps of 10, and 2048 GiB.
type cacheSizeValidator struct{}

func (cacheSizeValidator) Description(context.Context) string {
	return "a cache of 50 to 2040 GiB in steps of 10, or 2048 GiB"
}

func (v cacheSizeValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (cacheSizeValidator) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := req.ConfigValue.ValueInt64(); !validCacheSizeGiB(n) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid cache size",
			fmt.Sprintf("cache_size_gib is %d. It must be 50 to 2040 GiB in steps of 10, or 2048 GiB.", n))
	}
}

// validCacheSizeGiB reports whether a cache size is one the platform sells.
func validCacheSizeGiB(n int64) bool {
	return n == 2048 || (n >= 50 && n <= 2040 && n%10 == 0)
}

func (r *fileSystemResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_file_system"
}

func (r *fileSystemResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Phron File System: one shared file tree, with file locks and in-place writes, that Servers of one Workspace and Location mount at a path they choose " +
			"(`phron_file_system_mount`). It is made over a bucket of the Organization's Object Storage, and every file is copied to that bucket as a plain object a moment after it is closed. " +
			"The reserved cache is billed by the hour whether it is full or not, and operations above a monthly allowance are billed too; the bucket is billed by Object Storage. " +
			"Creating it waits until it is active. Destroying it removes the cache and keeps the bucket and its objects; it is refused while files are not yet copied to the bucket, " +
			"so wait until they are copied.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The File System id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name, 1 to 63 characters, unique among the Workspace's File Systems. The default mount path is `/mnt/<name>`. Changing it replaces the File System.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 63)},
				PlanModifiers: replace,
			},
			"workspace_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The Workspace it belongs to, for good. Empty means the Organization's default Workspace. Changing it replaces the File System.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"location": schema.StringAttribute{
				Required:      true,
				Description:   "The Location id it is in, for good: `fsn1` or `hel1` (see `data.phron_locations`). Only Servers of that Location can mount it. Changing it replaces the File System.",
				PlanModifiers: replace,
			},
			"bucket": schema.StringAttribute{
				Required:      true,
				Description:   "The full name (`phron_storage_bucket.full_name`) of an existing bucket of the Organization's Object Storage in this Workspace and Location. One bucket serves one File System at a time. The bucket and its objects are kept when the File System is destroyed. Changing it replaces the File System.",
				PlanModifiers: replace,
			},
			"cache_size_gib": schema.Int64Attribute{
				Required:    true,
				Description: "The reserved cache in GiB: 50 to 2040 in steps of 10, or 2048. It is billed by the hour whether it is full or not. Changing it resizes the File System in place, and Mounted Servers keep working; a shrink is refused when the files in the cache would not fit the smaller size.",
				Validators:  []validator.Int64{cacheSizeValidator{}},
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "\"provisioning\", \"active\", \"resizing\", \"degraded\" (one copy of the cache is being rebuilt; it still serves), \"stopped\" (the balance stayed used up; the bucket is untouched) or \"deleting\".",
			},
			"state_reason": schema.StringAttribute{
				Computed:    true,
				Description: "Why the state is not active, in words for the customer. Empty otherwise.",
			},
			"private_network_id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Private Network the File System is reachable on. It is made with the File System and belongs to it alone; every Server that mounts it is attached to that network.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"storage_key_id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Workspace Key that gives the File System access to the bucket. It is limited to that bucket, named for the File System, and cannot be deleted while the File System exists.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"hourly_price": schema.StringAttribute{
				Computed:    true,
				Description: "What one hour of the File System costs now (its cache, plus its own charge), before operations above the monthly allowance, as a decimal string in `currency`. Billed from the first whole hour it is active.",
			},
			"currency": schema.StringAttribute{
				Computed:      true,
				Description:   "The ISO 4217 currency of `hourly_price`: the currency of the Workspace's paying Wallet.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "When it was created (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *fileSystemResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	r.clients = c
}

// applyFileSystem copies what the API reports into the model. Every computed attribute is set from it.
func applyFileSystem(m *fileSystemModel, fs *phronv1.FileSystem) {
	m.ID = types.StringValue(fs.GetId())
	m.Name = types.StringValue(fs.GetName())
	m.WorkspaceID = types.StringValue(fs.GetWorkspaceId())
	m.Location = types.StringValue(fs.GetLocation())
	m.Bucket = types.StringValue(fs.GetBucket())
	m.CacheSizeGiB = types.Int64Value(int64(fs.GetCacheSizeGib()))
	m.State = types.StringValue(enumWord("FILE_SYSTEM_STATE_", fs.GetState().String()))
	m.StateReason = types.StringValue(fs.GetStateReason())
	m.PrivateNetworkID = types.StringValue(fs.GetPrivateNetworkId())
	m.StorageKeyID = types.StringValue(fs.GetStorageKeyId())
	m.Currency = types.StringValue(fs.GetPrice().GetCurrency())
	m.HourlyPrice = types.StringValue(fs.GetPrice().GetHourlyPrice())
	if ts := fs.GetCreatedAt(); ts != nil {
		m.CreatedAt = types.StringValue(ts.AsTime().UTC().Format(time.RFC3339))
	} else {
		m.CreatedAt = types.StringValue("")
	}
}

// fileSystemGone reports whether a File System is on its way out of the account: it is being deleted, or building
// it failed and the platform removed what it had started. Read drops such a File System from the state, so the next
// plan creates it again.
func fileSystemGone(fs *phronv1.FileSystem) bool {
	return fs.GetState() == phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING ||
		fs.GetState() == phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED
}

// stateReason is the state reason the API gave, or a plain sentence when it gave none.
func stateReason(fs *phronv1.FileSystem) string {
	if r := fs.GetStateReason(); r != "" {
		return r
	}
	return "the API gave no reason"
}

// fileSystemSettled reports whether a File System has finished a build, a resize or a change: it is active or
// degraded, and serves its Mounts. A state that ends the wait in failure is an error with its reason; the others
// (provisioning, resizing) keep the wait going.
func fileSystemSettled(fs *phronv1.FileSystem) (bool, error) {
	switch fs.GetState() {
	case phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE, phronv1.FileSystemState_FILE_SYSTEM_STATE_DEGRADED:
		return true, nil
	case phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED,
		phronv1.FileSystemState_FILE_SYSTEM_STATE_STOPPED,
		phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING:
		return false, fmt.Errorf("the File System is %s: %s", enumWord("FILE_SYSTEM_STATE_", fs.GetState().String()), stateReason(fs))
	}
	return false, nil
}

// getFileSystem reads one File System.
func (r *fileSystemResource) getFileSystem(ctx context.Context, id string) (*phronv1.FileSystem, error) {
	res, err := r.clients.FileSystem.GetFileSystem(ctx, connect.NewRequest(&phronv1.GetFileSystemRequest{FileSystemId: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetFileSystem(), nil
}

// waitFileSystem polls the File System until done reports it settled. It returns the last answer, which the caller
// records even when the wait fails.
func (r *fileSystemResource) waitFileSystem(ctx context.Context, id, what string, timeout time.Duration, done func(*phronv1.FileSystem) (bool, error)) (*phronv1.FileSystem, error) {
	var last *phronv1.FileSystem
	err := pollUntil(ctx, what, timeout, func(ctx context.Context) (bool, error) {
		fs, err := r.getFileSystem(ctx, id)
		if err != nil {
			return false, err
		}
		last = fs
		return done(fs)
	})
	return last, err
}

// fileSystemQuote asks the price of a cache size (or of a resize of fileSystemID, when it is set) and fails when that
// size cannot be had now. The price it returns is the one the create or the resize accepts.
func (r *fileSystemResource) fileSystemQuote(ctx context.Context, workspaceID, location string, sizeGiB int64, fileSystemID string) (*phronv1.FileSystemPrice, error) {
	var res *phronv1.QuoteFileSystemResponse
	err := retryUnavailable(ctx, func() error {
		out, err := r.clients.FileSystem.QuoteFileSystem(ctx, connect.NewRequest(&phronv1.QuoteFileSystemRequest{
			WorkspaceId:  workspaceID,
			Location:     location,
			CacheSizeGib: int32(sizeGiB),
			FileSystemId: fileSystemID,
		}))
		if err != nil {
			return err
		}
		res = out.Msg
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !res.GetAvailable() {
		return nil, fmt.Errorf("a %d GiB cache cannot be had now: %s", sizeGiB, res.GetUnavailableReason())
	}
	return res.GetPrice(), nil
}

func (r *fileSystemResource) doCreate(ctx context.Context, m *fileSystemModel) error {
	price, err := r.fileSystemQuote(ctx, m.WorkspaceID.ValueString(), m.Location.ValueString(), m.CacheSizeGiB.ValueInt64(), "")
	if err != nil {
		return err
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	cr := &phronv1.CreateFileSystemRequest{
		RequestId:           requestID,
		Name:                m.Name.ValueString(),
		WorkspaceId:         m.WorkspaceID.ValueString(),
		Location:            m.Location.ValueString(),
		Bucket:              m.Bucket.ValueString(),
		CacheSizeGib:        int32(m.CacheSizeGiB.ValueInt64()),
		AcceptedHourlyPrice: price.GetHourlyPrice(),
		AcceptedCurrency:    price.GetCurrency(),
	}
	var created *phronv1.FileSystem
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.FileSystem.CreateFileSystem(ctx, connect.NewRequest(cr))
		if err != nil {
			return err
		}
		created = res.Msg.GetFileSystem()
		return nil
	})
	if err != nil {
		return err
	}
	// The id is in state from here on: a failed wait leaves the File System tainted, not orphaned.
	applyFileSystem(m, created)
	last, err := r.waitFileSystem(ctx, created.GetId(), "the File System to be active", fileSystemCreateTimeout, fileSystemSettled)
	if last != nil {
		applyFileSystem(m, last)
	}
	return err
}

func (r *fileSystemResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m fileSystemModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.doCreate(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the File System failed", err)
	}
	// Nothing was created when the id is still unknown: there is no state to keep.
	if m.ID.IsUnknown() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *fileSystemResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m fileSystemModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fs, err := r.getFileSystem(ctx, m.ID.ValueString())
	if isNotFound(err) || (err == nil && fileSystemGone(fs)) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the File System failed", err)
		return
	}
	applyFileSystem(&m, fs)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// doResize changes the cache of an active File System in place. The API refuses a shrink that the files would not fit
// by settling the File System back at its old size, so the wait checks the size it ends at.
func (r *fileSystemResource) doResize(ctx context.Context, m *fileSystemModel) error {
	id := m.ID.ValueString()
	size := m.CacheSizeGiB.ValueInt64()
	price, err := r.fileSystemQuote(ctx, "", "", size, id)
	if err != nil {
		return err
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	err = retryUnavailable(ctx, func() error {
		_, err := r.clients.FileSystem.ResizeFileSystem(ctx, connect.NewRequest(&phronv1.ResizeFileSystemRequest{
			RequestId:           requestID,
			FileSystemId:        id,
			CacheSizeGib:        int32(size),
			AcceptedHourlyPrice: price.GetHourlyPrice(),
			AcceptedCurrency:    price.GetCurrency(),
		}))
		return err
	})
	if err != nil {
		return err
	}
	last, err := r.waitFileSystem(ctx, id, "the File System to be resized", fileSystemResizeTimeout, func(fs *phronv1.FileSystem) (bool, error) {
		done, err := fileSystemSettled(fs)
		if err != nil || !done {
			return done, err
		}
		if int64(fs.GetCacheSizeGib()) != size {
			return false, fmt.Errorf("the File System kept its %d GiB cache: %s", fs.GetCacheSizeGib(), stateReason(fs))
		}
		return true, nil
	})
	if last != nil {
		applyFileSystem(m, last)
	}
	return err
}

// Update changes the cache size, the one argument that is not a replacement. Every other argument is
// RequiresReplace, so it never reaches here.
func (r *fileSystemResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior fileSystemModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = prior.ID
	if err := r.doResize(ctx, &plan); err != nil {
		addErr(&resp.Diagnostics, "Resizing the File System failed", err)
		// The next refresh reads what the File System really is; keep the prior state until then.
		resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete removes the File System and waits until it is gone. The bucket and its objects are kept. A File System with
// Mounts is refused (the Mounts are destroyed first, as they depend on it), and so is one whose files are not yet
// copied to the bucket.
func (r *fileSystemResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m fileSystemModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	_, err := r.clients.FileSystem.DeleteFileSystem(ctx, connect.NewRequest(&phronv1.DeleteFileSystemRequest{FileSystemId: id}))
	if isNotFound(err) {
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Deleting the File System failed", err)
		return
	}
	err = pollUntil(ctx, "the File System to be deleted", fileSystemDeleteTimeout, func(ctx context.Context) (bool, error) {
		_, err := r.getFileSystem(ctx, id)
		if isNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Waiting for the File System to be deleted failed", err)
	}
}

// ImportState imports a File System by its id: `terraform import phron_file_system.x <file system id>`.
func (r *fileSystemResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
