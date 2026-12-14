package provider

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                = (*dedicatedStorageResource)(nil)
	_ resource.ResourceWithConfigure   = (*dedicatedStorageResource)(nil)
	_ resource.ResourceWithImportState = (*dedicatedStorageResource)(nil)
)

// NewDedicatedStorageResource returns the phron_dedicated_storage resource.
func NewDedicatedStorageResource() resource.Resource { return &dedicatedStorageResource{} }

type dedicatedStorageResource struct {
	clients *Clients
}

type dedicatedStorageModel struct {
	ID                 types.String `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	Location           types.String `tfsdk:"location"`
	WorkspaceID        types.String `tfsdk:"workspace_id"`
	AcceptedMonthlyFee types.String `tfsdk:"accepted_monthly_fee"`
	AcceptedCurrency   types.String `tfsdk:"accepted_currency"`
	Block              types.String `tfsdk:"block"`
	BlockCount         types.Int64  `tfsdk:"block_count"`
	RequestID          types.String `tfsdk:"request_id"`
	Region             types.String `tfsdk:"region"`
	EndpointURL        types.String `tfsdk:"endpoint_url"`
	State              types.String `tfsdk:"state"`
	ReservedBytes      types.Int64  `tfsdk:"reserved_bytes"`
	Blocks             types.Int64  `tfsdk:"blocks"`
	CreatedAt          types.String `tfsdk:"created_at"`
}

func (r *dedicatedStorageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dedicated_storage"
}

func (r *dedicatedStorageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Dedicated Object Storage: storage of the Organization's own in one Location, shared with no other Organization, with its own S3 endpoint and bucket names. It is bought in blocks: the create buys block_count blocks of the block you name (the blocks on offer are listed by data.phron_dedicated_storage_availability), and phron_dedicated_storage_blocks buys more later. The storage never grows by itself. It has a monthly fee, billed by the hour from the first whole hour it is active, which includes no storage; the usable bytes of the blocks bought (reserved_bytes) are billed at the storage rate (see phron_dedicated_storage_quote) whether they are filled or not. An Organization may have a limited number of dedicated storages (5 unless Phron changed it). Put buckets and keys in it with dedicated_storage_id on phron_storage_bucket and phron_storage_key. Destroying it deletes every bucket and object in it, for good; the destroy waits until the storage is gone, since its name stays taken until then.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The dedicated storage's id.",
				PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "A name for it, 1 to 63 letters, digits, spaces, `-`, `_` and `.`, unique among the Workspace's dedicated storages. Changing it replaces the storage.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"location": schema.StringAttribute{
				Required:      true,
				Description:   "The Location id it lives in (data.phron_locations). Changing it replaces the storage.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"workspace_id": schema.StringAttribute{
				Optional:      true,
				Description:   "The Workspace it belongs to. Empty means the Organization's default Workspace. Changing it replaces the storage.",
				PlanModifiers: []planmodifier.String{replaceUnlessImported()},
			},
			"accepted_monthly_fee": schema.StringAttribute{
				Required:    true,
				Description: "The monthly fee you accept, exactly as data.phron_dedicated_storage_quote answers it (for example \"10.00\"). The create fails when the price in force differs, so a price change is never accepted silently. Read only at creation: a later change updates the state and nothing else.",
			},
			"accepted_currency": schema.StringAttribute{
				Required:    true,
				Description: "The currency of accepted_monthly_fee, as the quote answers it (for example \"EUR\"). Read only at creation, like accepted_monthly_fee.",
			},
			"block": schema.StringAttribute{
				Required:    true,
				Description: "The block to buy first: its key, as data.phron_dedicated_storage_availability lists it for the Location (`blocks[*].key`). A block is a size of dedicated storage; its usable bytes are reserved from the first whole hour the storage is active and billed whether they are filled or not. A key stays valid only until the Location's capacity changes. Read only at creation, like accepted_monthly_fee: a later change updates the state and nothing else, so it neither buys a block nor replaces the storage (and its data); buy more space with phron_dedicated_storage_blocks.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"block_count": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(1),
				Description: "How many blocks of block to buy with the create (default 1). All or nothing: every block is bought or the create fails. Read only at creation, like block.",
				Validators:  []validator.Int64{int64validator.Between(1, math.MaxInt32)},
			},
			"request_id": schema.StringAttribute{
				Computed:      true,
				Description:   "The idempotency key the provider sent with the create, so a retried create cannot make a second storage.",
				PlanModifiers: keep,
			},
			"region": schema.StringAttribute{
				Computed:      true,
				Description:   "The S3 signing region of the Location, for example \"eu-fsn-1\".",
				PlanModifiers: keep,
			},
			"endpoint_url": schema.StringAttribute{
				Computed:      true,
				Description:   "The S3 endpoint of this storage (path-style).",
				PlanModifiers: keep,
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "The storage state, for example \"active\" or \"frozen\" (its access is blocked and its data is kept, while the Workspace's balance or a spending limit stops it).",
			},
			"reserved_bytes": schema.Int64Attribute{
				Computed:      true,
				Description:   "The usable bytes of all the blocks bought for this storage together: the create's blocks and every phron_dedicated_storage_blocks purchase. Billed at the storage rate whether they are filled or not.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"blocks": schema.Int64Attribute{
				Computed:      true,
				Description:   "How many blocks have been bought for this storage, in all.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "When it was created, RFC 3339.",
				PlanModifiers: keep,
			},
		},
	}
}

func (r *dedicatedStorageResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

// fromHive copies what the API answers into the model.
func (m *dedicatedStorageModel) fromHive(h *phronv1.DedicatedHive) {
	m.ID = types.StringValue(h.GetId())
	m.Name = types.StringValue(h.GetName())
	m.Location = types.StringValue(h.GetLocation())
	m.Region = types.StringValue(h.GetRegion())
	m.EndpointURL = types.StringValue(h.GetEndpointUrl())
	m.State = types.StringValue(enumWord("STORAGE_TENANT_STATE_", h.GetState().String()))
	m.ReservedBytes = types.Int64Value(h.GetReservedBytes())
	m.Blocks = types.Int64Value(int64(h.GetBlocks()))
	if h.GetCreatedAt() != nil {
		m.CreatedAt = types.StringValue(h.GetCreatedAt().AsTime().UTC().Format(time.RFC3339))
	} else {
		m.CreatedAt = types.StringValue("")
	}
	// The API names the Workspace it resolved; keep an empty configuration empty.
	if !m.WorkspaceID.IsNull() && m.WorkspaceID.ValueString() != "" {
		m.WorkspaceID = types.StringValue(h.GetWorkspaceId())
	}
}

// createRequest builds the CreateDedicatedHive call: the block and how many of it the create buys go with it.
func (m *dedicatedStorageModel) createRequest(requestID string) *phronv1.CreateDedicatedHiveRequest {
	return &phronv1.CreateDedicatedHiveRequest{
		WorkspaceId:        m.WorkspaceID.ValueString(),
		Location:           m.Location.ValueString(),
		Name:               m.Name.ValueString(),
		RequestId:          requestID,
		AcceptedMonthlyFee: m.AcceptedMonthlyFee.ValueString(),
		AcceptedCurrency:   m.AcceptedCurrency.ValueString(),
		Block:              m.Block.ValueString(),
		BlockCount:         int32(m.BlockCount.ValueInt64()),
	}
}

// findHive lists the Workspace's dedicated storages and returns the one with the id, or nil.
func findHive(ctx context.Context, c *Clients, workspaceID, id string) (*phronv1.DedicatedHive, error) {
	res, err := c.Storage.ListDedicatedHives(ctx, connect.NewRequest(&phronv1.ListDedicatedHivesRequest{WorkspaceId: workspaceID}))
	if err != nil {
		return nil, err
	}
	for _, h := range res.Msg.GetHives() {
		if h.GetId() == id {
			return h, nil
		}
	}
	return nil, nil
}

// getHive reads one dedicated storage of the Workspace; one the list no longer has is NotFound.
func getHive(ctx context.Context, c *Clients, workspaceID, id string) (*phronv1.DedicatedHive, error) {
	h, err := findHive(ctx, c, workspaceID, id)
	if err == nil && h == nil {
		return nil, errNotFound("dedicated storage " + id)
	}
	return h, err
}

// hiveUsable reports whether a dedicated storage has finished preparing or taking added space: it is no longer
// provisioning. A failed storage ends the wait with an error.
func hiveUsable(h *phronv1.DedicatedHive) (bool, error) {
	switch h.GetState() {
	case phronv1.StorageTenantState_STORAGE_TENANT_STATE_PROVISIONING:
		return false, nil
	case phronv1.StorageTenantState_STORAGE_TENANT_STATE_FAILED:
		return false, fmt.Errorf("the dedicated storage %s is in the failed state; destroy it and create a new one", h.GetId())
	}
	return true, nil
}

func (r *dedicatedStorageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m dedicatedStorageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	requestID, err := newRequestID()
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the dedicated storage failed", err)
		return
	}
	m.RequestID = types.StringValue(requestID)
	createReq := m.createRequest(requestID)
	var hive *phronv1.DedicatedHive
	// The request_id makes the create idempotent, so a dropped answer is retried safely.
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Storage.CreateDedicatedHive(ctx, connect.NewRequest(createReq))
		if err != nil {
			return err
		}
		hive = res.Msg.GetHive()
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the dedicated storage failed", err)
		return
	}
	m.fromHive(hive)
	// Saved before the wait, so a storage that fails or times out is in the state and a destroy removes it.
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	last, err := awaitState(ctx, "the dedicated storage to be ready", storageTimeout,
		func(ctx context.Context) (*phronv1.DedicatedHive, error) {
			return getHive(ctx, r.clients, m.WorkspaceID.ValueString(), m.ID.ValueString())
		}, hiveUsable)
	if last != nil {
		m.fromHive(last)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err != nil {
		addErr(&resp.Diagnostics, "Preparing the dedicated storage failed", err)
	}
}

func (r *dedicatedStorageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m dedicatedStorageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	h, err := findHive(ctx, r.clients, m.WorkspaceID.ValueString(), m.ID.ValueString())
	if isNotFound(err) || (err == nil && (h == nil || h.GetState() == phronv1.StorageTenantState_STORAGE_TENANT_STATE_DELETING)) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the dedicated storage failed", err)
		return
	}
	m.fromHive(h)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update only takes accepted_monthly_fee, accepted_currency, block and block_count into the state: the API reads them
// at creation only.
func (r *dedicatedStorageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior dedicatedStorageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	prior.AcceptedMonthlyFee, prior.AcceptedCurrency = plan.AcceptedMonthlyFee, plan.AcceptedCurrency
	prior.Block, prior.BlockCount = plan.Block, plan.BlockCount
	resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
}

func (r *dedicatedStorageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m dedicatedStorageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The storage keeps its name until the delete has finished, so wait for it to be gone: a destroy followed by a
	// create of the same name would otherwise be refused as a duplicate.
	err := deleteUntilGone(ctx, "the dedicated storage to be deleted", storageTimeout,
		func(ctx context.Context) error {
			_, err := r.clients.Storage.DeleteStorage(ctx, connect.NewRequest(&phronv1.DeleteStorageRequest{
				// The API asks for the storage's name as the typed confirmation.
				Confirmation:    m.Name.ValueString(),
				WorkspaceId:     m.WorkspaceID.ValueString(),
				DedicatedHiveId: m.ID.ValueString(),
			}))
			return err
		},
		func(ctx context.Context) (*phronv1.DedicatedHive, error) {
			return getHive(ctx, r.clients, m.WorkspaceID.ValueString(), m.ID.ValueString())
		},
		func(*phronv1.DedicatedHive) (bool, error) { return false, nil })
	if err != nil {
		addErr(&resp.Diagnostics, "Deleting the dedicated storage failed", err)
	}
}

// ImportState imports by id, or by "<workspace_id>/<id>" for a storage outside the default Workspace.
func (r *dedicatedStorageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if ws, rest, ok := strings.Cut(req.ID, "/"); ok {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace_id"), ws)...)
		id = rest
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
