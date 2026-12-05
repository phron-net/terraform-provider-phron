package provider

import (
	"context"
	"fmt"
	"math"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource              = (*dedicatedStorageBlocksResource)(nil)
	_ resource.ResourceWithConfigure = (*dedicatedStorageBlocksResource)(nil)
)

// NewDedicatedStorageBlocksResource returns the phron_dedicated_storage_blocks resource.
func NewDedicatedStorageBlocksResource() resource.Resource { return &dedicatedStorageBlocksResource{} }

type dedicatedStorageBlocksResource struct {
	clients *Clients
}

type dedicatedStorageBlocksModel struct {
	ID                 types.String `tfsdk:"id"`
	DedicatedStorageID types.String `tfsdk:"dedicated_storage_id"`
	WorkspaceID        types.String `tfsdk:"workspace_id"`
	Block              types.String `tfsdk:"block"`
	BlockCount         types.Int64  `tfsdk:"block_count"`
	RequestID          types.String `tfsdk:"request_id"`
}

func (r *dedicatedStorageBlocksResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dedicated_storage_blocks"
}

func (r *dedicatedStorageBlocksResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A purchase of blocks for an existing dedicated storage (phron_dedicated_storage). A dedicated storage never grows by itself: each block bought reserves its usable bytes, which are billed at the storage rate from then on whether they are filled or not. The purchase is all or nothing, and the apply waits until the added space is usable (if that takes more than 15 minutes, or the wait fails, the apply only warns and keeps the purchase: an error would taint the resource, and replacing it would buy the blocks again). It happens once, when the resource is created: block and block_count are read only then, so a later change to them updates the state and buys nothing (a block key that changes because the Location's capacity changed buys nothing either); to buy more space, add another phron_dedicated_storage_blocks resource. The API has no call that returns a block, so destroying this resource only removes the purchase from the state: the blocks stay with the storage and are billed until the storage is deleted. Changing dedicated_storage_id replaces the resource, which buys the blocks for the new storage. The blocks on offer in a Location are listed by data.phron_dedicated_storage_availability.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The purchase's id: the request_id sent with it.",
				PlanModifiers: keep,
			},
			"dedicated_storage_id": schema.StringAttribute{
				Required:      true,
				Description:   "The dedicated storage (phron_dedicated_storage.id) to add the blocks to. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"workspace_id": schema.StringAttribute{
				Optional:    true,
				Description: "The Workspace the dedicated storage belongs to (phron_dedicated_storage.workspace_id). Empty means the Organization's default Workspace.",
			},
			"block": schema.StringAttribute{
				Required:    true,
				Description: "The block to buy: its key, as data.phron_dedicated_storage_availability lists it for the storage's Location (`blocks[*].key`). A key stays valid only until the Location's capacity changes. Read only at the purchase: a later change updates the state and buys nothing.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"block_count": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(1),
				Description: "How many blocks of block to buy at once (default 1). All or nothing: every block is added or none is. Read only at the purchase, like block.",
				Validators:  []validator.Int64{int64validator.Between(1, math.MaxInt32)},
			},
			"request_id": schema.StringAttribute{
				Computed:      true,
				Description:   "The idempotency key the provider sent with the purchase, so a retried call cannot buy twice.",
				PlanModifiers: keep,
			},
		},
	}
}

func (r *dedicatedStorageBlocksResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	r.clients = c
}

// buy sends the purchase with a request_id made for this attempt and keeps it for every retry of the call, so the API
// never buys twice. It sets id and request_id on the model.
func (r *dedicatedStorageBlocksResource) buy(ctx context.Context, m *dedicatedStorageBlocksModel) error {
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	m.ID, m.RequestID = types.StringValue(requestID), types.StringValue(requestID)
	buyReq := &phronv1.BuyDedicatedHiveBlocksRequest{
		DedicatedHiveId: m.DedicatedStorageID.ValueString(),
		Block:           m.Block.ValueString(),
		BlockCount:      int32(m.BlockCount.ValueInt64()),
		RequestId:       requestID,
	}
	return retryUnavailable(ctx, func() error {
		_, err := r.clients.Storage.BuyDedicatedHiveBlocks(ctx, connect.NewRequest(buyReq))
		return err
	})
}

// waitUsable waits until the storage has finished taking the added space: the API answers the purchase at once, and the
// space is usable once the storage is active again.
func (r *dedicatedStorageBlocksResource) waitUsable(ctx context.Context, m *dedicatedStorageBlocksModel) error {
	return pollUntil(ctx, "the added space to be ready", storageTimeout, func(ctx context.Context) (bool, error) {
		h, err := findHive(ctx, r.clients, m.WorkspaceID.ValueString(), m.DedicatedStorageID.ValueString())
		if err != nil {
			return false, err
		}
		if h == nil {
			return false, fmt.Errorf("the dedicated storage %s is gone", m.DedicatedStorageID.ValueString())
		}
		switch h.GetState() {
		case phronv1.StorageTenantState_STORAGE_TENANT_STATE_PROVISIONING:
			return false, nil
		case phronv1.StorageTenantState_STORAGE_TENANT_STATE_FAILED:
			return false, fmt.Errorf("the dedicated storage %s is in the failed state", m.DedicatedStorageID.ValueString())
		}
		return true, nil
	})
}

func (r *dedicatedStorageBlocksResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m dedicatedStorageBlocksModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.buy(ctx, &m); err != nil {
		addErr(&resp.Diagnostics, "Buying the blocks failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A wait that fails or times out only warns. The blocks are bought and billed either way, and an error here would
	// taint the resource, so the next apply would replace it and buy the blocks a second time.
	if err := r.waitUsable(ctx, &m); err != nil {
		resp.Diagnostics.AddWarning("The added space is not usable yet", fmt.Sprintf("The blocks are bought and stay in the state, but the wait for the dedicated storage to take them ended: %s. Run terraform apply again, or read the storage's state, before you rely on the added space.", describe(err)))
	}
}

// Read keeps the purchase while its dedicated storage exists: the API does not list purchases, so there is nothing
// else to read. A storage that is gone takes its blocks with it.
func (r *dedicatedStorageBlocksResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m dedicatedStorageBlocksModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	h, err := findHive(ctx, r.clients, m.WorkspaceID.ValueString(), m.DedicatedStorageID.ValueString())
	if isNotFound(err) || (err == nil && (h == nil || h.GetState() == phronv1.StorageTenantState_STORAGE_TENANT_STATE_DELETING)) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the dedicated storage failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update takes block, block_count and workspace_id into the state and calls nothing: the purchase was made once, at the
// create, and the API has no call that changes or returns it.
func (r *dedicatedStorageBlocksResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior dedicatedStorageBlocksModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	prior.Block, prior.BlockCount, prior.WorkspaceID = plan.Block, plan.BlockCount, plan.WorkspaceID
	resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
}

// Delete only forgets the purchase: the API has no call that returns a block.
func (r *dedicatedStorageBlocksResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m dedicatedStorageBlocksModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	h, err := findHive(ctx, r.clients, m.WorkspaceID.ValueString(), m.DedicatedStorageID.ValueString())
	if err == nil && h != nil && h.GetState() != phronv1.StorageTenantState_STORAGE_TENANT_STATE_DELETING {
		resp.Diagnostics.AddWarning(
			"The bought blocks stay with the dedicated storage",
			fmt.Sprintf("The API has no call that returns a block, so the blocks this resource bought stay with the dedicated storage %s and are billed until the storage is deleted. Terraform has only forgotten the purchase.", m.DedicatedStorageID.ValueString()),
		)
	}
}
