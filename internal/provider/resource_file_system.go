package provider

import (
	"context"
	"fmt"
	"strings"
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
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                = (*fileSystemResource)(nil)
	_ resource.ResourceWithConfigure   = (*fileSystemResource)(nil)
	_ resource.ResourceWithImportState = (*fileSystemResource)(nil)
)

// The cache sizes the platform sells, in GiB: minCacheGiB to maxCacheGiB in steps of cacheStepGiB, and fullCacheGiB.
const (
	minCacheGiB  = 50
	maxCacheGiB  = 2040
	cacheStepGiB = 10
	fullCacheGiB = 2048
)

// Waits of the File System resource. A create builds the File System's storage, which takes minutes; a delete removes it.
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

// cacheSizeValidator accepts the cache sizes the platform sells.
type cacheSizeValidator struct{}

func (cacheSizeValidator) Description(context.Context) string {
	return fmt.Sprintf("a cache of %d to %d GiB in steps of %d, or %d GiB", minCacheGiB, maxCacheGiB, cacheStepGiB, fullCacheGiB)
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
			fmt.Sprintf("cache_size_gib is %d. It must be %d to %d GiB in steps of %d, or %d GiB.", n, minCacheGiB, maxCacheGiB, cacheStepGiB, fullCacheGiB))
	}
}

// validCacheSizeGiB reports whether a cache size is one the platform sells.
func validCacheSizeGiB(n int64) bool {
	return n == fullCacheGiB || (n >= minCacheGiB && n <= maxCacheGiB && n%cacheStepGiB == 0)
}

// trimmedString accepts a value the API keeps as it is written: it trims a name and a path, so a value with spaces
// around it would come back different from the configuration.
type trimmedString struct{}

func (trimmedString) Description(context.Context) string {
	return "without spaces around it"
}

func (v trimmedString) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (trimmedString) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if s := req.ConfigValue.ValueString(); s != strings.TrimSpace(s) {
		resp.Diagnostics.AddAttributeError(req.Path, "Spaces around the value",
			fmt.Sprintf("%q has spaces around it. The API trims them, so the state would differ from the configuration; remove the spaces.", s))
	}
}

func (r *fileSystemResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_file_system"
}

func (r *fileSystemResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Phron File System: one shared file tree, with file locks and in-place writes, that Servers of one Workspace and Location mount at a path they choose (`phron_file_system_mount`). " +
			"It is made over a bucket of the Organization's Object Storage, and every file is copied to that bucket as a plain object a moment after it is closed. " +
			"The reserved cache is billed by the hour whether it is full or not, and operations above a monthly allowance are billed too; the bucket is billed by Object Storage. " +
			"Creating it waits until it is active. Destroying it removes the cache and keeps the bucket and its objects; the API refuses it while files are not yet copied to the bucket, so wait until they are. " +
			"A Workspace holds up to 10 File Systems and a File System up to 64 Mounts. Objects uploaded straight to the bucket with S3 appear in the File System only after the bucket is read again, which the console's \"Read the bucket again\" button does.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The File System id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name, 1 to 63 characters, unique among the Workspace's File Systems, without spaces around it. The default mount path is `/mnt/<name>`. Changing it replaces the File System.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 63), trimmedString{}},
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
				Required: true,
				Description: "The full name (`phron_storage_bucket.full_name`) of an existing bucket of the Organization's Object Storage in this Workspace and Location. One bucket serves one File System at a time. " +
					"Phron turns versioning on in the bucket and expires its noncurrent versions after 7 days when the File System is created. The bucket and its objects are kept when the File System is destroyed. Changing it replaces the File System.",
				PlanModifiers: replace,
			},
			"cache_size_gib": schema.Int64Attribute{
				Required: true,
				Description: fmt.Sprintf("The reserved cache in GiB: %d to %d in steps of %d, or %d. It is billed by the hour whether it is full or not. "+
					"Changing it resizes the File System in place, and Mounted Servers keep working; a shrink is refused when the files in the cache would not fit the smaller size.",
					minCacheGiB, maxCacheGiB, cacheStepGiB, fullCacheGiB),
				Validators: []validator.Int64{cacheSizeValidator{}},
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

// rfc3339 renders a timestamp as RFC 3339 in UTC; an unset one is "".
func rfc3339(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.AsTime().UTC().Format(time.RFC3339)
}

// applyFileSystem copies what the API reports into the model.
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
	m.CreatedAt = types.StringValue(rfc3339(fs.GetCreatedAt()))
}

// fileSystemGone reports whether a File System is on its way out of the account: it is being deleted, or building
// it failed and the platform removed what it had started. Read drops such a File System from the state, so the next
// plan creates it again.
func fileSystemGone(fs *phronv1.FileSystem) bool {
	return fs.GetState() == phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING ||
		fs.GetState() == phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED
}

// reasonOrDefault is the state reason the API gave, or a plain sentence when it gave none.
func reasonOrDefault(fs *phronv1.FileSystem) string {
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
		return false, fmt.Errorf("the File System is %s: %s", enumWord("FILE_SYSTEM_STATE_", fs.GetState().String()), reasonOrDefault(fs))
	}
	return false, nil
}

// getFileSystem reads one File System.
func getFileSystem(ctx context.Context, c *Clients, id string) (*phronv1.FileSystem, error) {
	res, err := c.FileSystem.GetFileSystem(ctx, connect.NewRequest(&phronv1.GetFileSystemRequest{FileSystemId: id}))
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
		fs, err := getFileSystem(ctx, r.clients, id)
		if err != nil {
			return false, err
		}
		last = fs
		return done(fs)
	})
	return last, err
}

// quoteFileSystem asks the price of a cache size, for a create (req names the Workspace and Location) or a resize
// (req names the File System). It fails when that size cannot be had now.
func (r *fileSystemResource) quoteFileSystem(ctx context.Context, req *phronv1.QuoteFileSystemRequest) (*phronv1.FileSystemPrice, error) {
	var res *phronv1.QuoteFileSystemResponse
	err := retryUnavailable(ctx, func() error {
		out, err := r.clients.FileSystem.QuoteFileSystem(ctx, connect.NewRequest(req))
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
		reason := res.GetUnavailableReason()
		if reason == "" {
			reason = "the API gave no reason"
		}
		return nil, fmt.Errorf("a %d GiB cache cannot be had now: %s", req.GetCacheSizeGib(), reason)
	}
	return res.GetPrice(), nil
}

// doCreate makes the File System and waits until it is active. The id is in the model from the moment the API
// answers, so a failed wait leaves the File System tainted rather than orphaned.
func (r *fileSystemResource) doCreate(ctx context.Context, m *fileSystemModel) error {
	price, err := r.quoteFileSystem(ctx, &phronv1.QuoteFileSystemRequest{
		WorkspaceId:  m.WorkspaceID.ValueString(),
		Location:     m.Location.ValueString(),
		CacheSizeGib: int32(m.CacheSizeGiB.ValueInt64()),
	})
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

// doRead refreshes the model from the API. gone is true when the File System is no longer there, or is on its way
// out: the caller then drops it from the state.
func (r *fileSystemResource) doRead(ctx context.Context, m *fileSystemModel) (gone bool, err error) {
	fs, err := getFileSystem(ctx, r.clients, m.ID.ValueString())
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if fileSystemGone(fs) {
		return true, nil
	}
	applyFileSystem(m, fs)
	return false, nil
}

func (r *fileSystemResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m fileSystemModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the File System failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// doResize changes the cache of an active File System in place. The API refuses a shrink that the files would not fit
// by settling the File System back at its old size, so the wait checks the size it ends at.
func (r *fileSystemResource) doResize(ctx context.Context, m *fileSystemModel) error {
	id := m.ID.ValueString()
	size := m.CacheSizeGiB.ValueInt64()
	price, err := r.quoteFileSystem(ctx, &phronv1.QuoteFileSystemRequest{FileSystemId: id, CacheSizeGib: int32(size)})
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
			return false, fmt.Errorf("the File System kept its %d GiB cache: %s", fs.GetCacheSizeGib(), reasonOrDefault(fs))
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

// doDelete removes the File System and waits until it is gone. The bucket and its objects are kept. A delete the API
// ends in FAILED is an error with its reason, not a wait to the timeout.
func (r *fileSystemResource) doDelete(ctx context.Context, id string) error {
	_, err := r.clients.FileSystem.DeleteFileSystem(ctx, connect.NewRequest(&phronv1.DeleteFileSystemRequest{FileSystemId: id}))
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return pollUntil(ctx, "the File System to be deleted", fileSystemDeleteTimeout, func(ctx context.Context) (bool, error) {
		fs, err := getFileSystem(ctx, r.clients, id)
		if isNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if fs.GetState() == phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED {
			return false, fmt.Errorf("the File System could not be deleted: %s", reasonOrDefault(fs))
		}
		return false, nil
	})
}

func (r *fileSystemResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m fileSystemModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doDelete(ctx, m.ID.ValueString()); err != nil {
		addErr(&resp.Diagnostics, "Deleting the File System failed", err)
	}
}

// ImportState imports a File System by its id: `terraform import phron_file_system.x <file system id>`.
func (r *fileSystemResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
