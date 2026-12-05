package provider

import (
	"context"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

// fakeDedicatedService answers the calls the dedicated storage resources and data source make.
type fakeDedicatedService struct {
	phronv1connect.UnimplementedStorageServiceHandler

	mu sync.Mutex
	// hive is the one dedicated storage; nil means there is none.
	hive *phronv1.DedicatedHive
	// growingPolls is how many list answers still show the storage taking added space (provisioning) after a purchase.
	growingPolls int
	bought       []*phronv1.BuyDedicatedHiveBlocksRequest
	asked        []*phronv1.GetStorageAvailabilityRequest
	blocks       []*phronv1.StorageBlock
}

// seen returns what the fake has been asked, under its lock.
func (f *fakeDedicatedService) seen() (bought []*phronv1.BuyDedicatedHiveBlocksRequest, asked []*phronv1.GetStorageAvailabilityRequest, growingPolls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bought, f.asked, f.growingPolls
}

func (f *fakeDedicatedService) ListDedicatedHives(_ context.Context, _ *connect.Request[phronv1.ListDedicatedHivesRequest]) (*connect.Response[phronv1.ListDedicatedHivesResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := &phronv1.ListDedicatedHivesResponse{}
	if f.hive != nil {
		h := &phronv1.DedicatedHive{Id: f.hive.GetId(), State: f.hive.GetState(), ReservedBytes: f.hive.GetReservedBytes(), Blocks: f.hive.GetBlocks()}
		if f.growingPolls > 0 {
			f.growingPolls--
			h.State = phronv1.StorageTenantState_STORAGE_TENANT_STATE_PROVISIONING
		}
		out.Hives = append(out.Hives, h)
	}
	return connect.NewResponse(out), nil
}

func (f *fakeDedicatedService) BuyDedicatedHiveBlocks(_ context.Context, req *connect.Request[phronv1.BuyDedicatedHiveBlocksRequest]) (*connect.Response[phronv1.BuyDedicatedHiveBlocksResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bought = append(f.bought, req.Msg)
	f.growingPolls = 2
	f.hive.Blocks += req.Msg.GetBlockCount()
	f.hive.ReservedBytes += int64(req.Msg.GetBlockCount()) * 1000
	return connect.NewResponse(&phronv1.BuyDedicatedHiveBlocksResponse{Hive: &phronv1.DedicatedHive{
		Id: f.hive.GetId(), State: phronv1.StorageTenantState_STORAGE_TENANT_STATE_PROVISIONING, ReservedBytes: f.hive.GetReservedBytes(), Blocks: f.hive.GetBlocks(),
	}}), nil
}

func (f *fakeDedicatedService) GetStorageAvailability(_ context.Context, req *connect.Request[phronv1.GetStorageAvailabilityRequest]) (*connect.Response[phronv1.GetStorageAvailabilityResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, req.Msg)
	return connect.NewResponse(&phronv1.GetStorageAvailabilityResponse{
		Location: req.Msg.GetLocation(), Placement: req.Msg.GetPlacement(), Available: len(f.blocks) > 0, Blocks: f.blocks,
	}), nil
}

func TestDedicatedStorageSchemasAreValid(t *testing.T) {
	ctx := context.Background()
	for name, r := range map[string]resource.Resource{
		"phron_dedicated_storage":        &dedicatedStorageResource{},
		"phron_dedicated_storage_blocks": &dedicatedStorageBlocksResource{},
	} {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
			t.Fatalf("%s: %v", name, diags)
		}
	}
	var ds datasource.SchemaResponse
	(&dedicatedStorageAvailabilityDataSource{}).Schema(ctx, datasource.SchemaRequest{}, &ds)
	if diags := ds.Schema.ValidateImplementation(ctx); diags.HasError() {
		t.Fatalf("phron_dedicated_storage_availability: %v", diags)
	}
}

func TestDedicatedStorageCreateSendsTheBlock(t *testing.T) {
	m := &dedicatedStorageModel{
		Name: types.StringValue("archive"), Location: types.StringValue("fsn1"), WorkspaceID: types.StringNull(),
		AcceptedMonthlyFee: types.StringValue("10.00"), AcceptedCurrency: types.StringValue("EUR"),
		Block: types.StringValue("large"), BlockCount: types.Int64Value(3),
	}
	req := m.createRequest("rid-1")
	if req.GetBlock() != "large" || req.GetBlockCount() != 3 {
		t.Fatalf("block = %q, block_count = %d; want large and 3", req.GetBlock(), req.GetBlockCount())
	}
	if req.GetRequestId() != "rid-1" || req.GetLocation() != "fsn1" || req.GetName() != "archive" || req.GetAcceptedMonthlyFee() != "10.00" || req.GetAcceptedCurrency() != "EUR" {
		t.Fatalf("the rest of the create request: %v", req)
	}
}

func TestDedicatedStorageReadsTheReservedSpace(t *testing.T) {
	var m dedicatedStorageModel
	m.fromHive(&phronv1.DedicatedHive{
		Id: "ds-1", State: phronv1.StorageTenantState_STORAGE_TENANT_STATE_ACTIVE, ReservedBytes: 5_000_000_000_000, Blocks: 3,
	})
	if m.ReservedBytes.ValueInt64() != 5_000_000_000_000 || m.Blocks.ValueInt64() != 3 || m.State.ValueString() != "active" {
		t.Fatalf("reserved_bytes = %v, blocks = %v, state = %v", m.ReservedBytes, m.Blocks, m.State)
	}
}

func newBlocksModel(count int64) *dedicatedStorageBlocksModel {
	return &dedicatedStorageBlocksModel{
		ID: types.StringUnknown(), DedicatedStorageID: types.StringValue("ds-1"), WorkspaceID: types.StringNull(),
		Block: types.StringValue("large"), BlockCount: types.Int64Value(count), RequestID: types.StringUnknown(),
	}
}

func TestDedicatedStorageBlocksBuyAndWait(t *testing.T) {
	ctx := context.Background()
	fake := &fakeDedicatedService{hive: &phronv1.DedicatedHive{Id: "ds-1", State: phronv1.StorageTenantState_STORAGE_TENANT_STATE_ACTIVE, ReservedBytes: 1000, Blocks: 1}}
	r := &dedicatedStorageBlocksResource{clients: newTestClients(t, nil, fake)}

	m := newBlocksModel(3)
	if err := r.buy(ctx, m); err != nil {
		t.Fatalf("buy: %v", err)
	}
	bought, _, _ := fake.seen()
	if len(bought) != 1 {
		t.Fatalf("want one purchase, got %d", len(bought))
	}
	got := bought[0]
	if got.GetDedicatedHiveId() != "ds-1" || got.GetBlock() != "large" || got.GetBlockCount() != 3 {
		t.Fatalf("purchase: %v", got)
	}
	// The key the API saw is the key kept in the state, and the id of the purchase.
	if got.GetRequestId() == "" || got.GetRequestId() != m.RequestID.ValueString() || got.GetRequestId() != m.ID.ValueString() {
		t.Fatalf("request_id %q, state request_id %q, id %q", got.GetRequestId(), m.RequestID.ValueString(), m.ID.ValueString())
	}

	if err := r.waitUsable(ctx, m); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if _, _, left := fake.seen(); left != 0 {
		t.Fatalf("the wait ended while the storage still took the added space (%d answers left)", left)
	}
}

func TestDedicatedStorageBlocksWaitFailures(t *testing.T) {
	ctx := context.Background()
	fake := &fakeDedicatedService{}
	r := &dedicatedStorageBlocksResource{clients: newTestClients(t, nil, fake)}
	m := newBlocksModel(1)
	if err := r.waitUsable(ctx, m); err == nil {
		t.Fatal("a storage that is gone must fail the wait")
	}
	fake.hive = &phronv1.DedicatedHive{Id: "ds-1", State: phronv1.StorageTenantState_STORAGE_TENANT_STATE_FAILED}
	if err := r.waitUsable(ctx, m); err == nil {
		t.Fatal("a storage in the failed state must fail the wait")
	}
}

func TestDedicatedStorageAvailabilityBlocks(t *testing.T) {
	ctx := context.Background()
	fake := &fakeDedicatedService{blocks: []*phronv1.StorageBlock{
		{Key: "large", UsableBytes: 8_000_000_000_000, Available: 2},
		{Key: "small", UsableBytes: 1_000_000_000_000, Available: 7},
	}}
	d := &dedicatedStorageAvailabilityDataSource{clients: newTestClients(t, nil, fake)}

	var schemaResp datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &schemaResp)
	objectType, ok := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	values := map[string]tftypes.Value{}
	for name, attrType := range objectType.AttributeTypes {
		values[name] = tftypes.NewValue(attrType, nil)
	}
	values["location"] = tftypes.NewValue(tftypes.String, "fsn1")

	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, nil)}}
	d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, values)}}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}

	_, asked, _ := fake.seen()
	if len(asked) != 1 || asked[0].GetPlacement() != phronv1.StoragePlacement_STORAGE_PLACEMENT_DEDICATED || asked[0].GetLocation() != "fsn1" {
		t.Fatalf("the availability asked about: %v", asked)
	}
	var blocks []storageBlockModel
	if diags := resp.State.GetAttribute(ctx, path.Root("blocks"), &blocks); diags.HasError() {
		t.Fatalf("blocks: %v", diags)
	}
	if len(blocks) != 2 || blocks[0].Key.ValueString() != "large" || blocks[0].UsableBytes.ValueInt64() != 8_000_000_000_000 || blocks[0].Available.ValueInt64() != 2 || blocks[1].Key.ValueString() != "small" {
		t.Fatalf("blocks, in the order the API answered: %+v", blocks)
	}
	var maxBytes types.Int64
	if diags := resp.State.GetAttribute(ctx, path.Root("max_bytes"), &maxBytes); diags.HasError() || !maxBytes.IsNull() {
		t.Fatalf("max_bytes the API did not give must be null: %v %v", maxBytes, diags)
	}
}

func TestStorageBlocksFromNoneIsAnEmptyList(t *testing.T) {
	if got := storageBlocksFrom(nil); got == nil || len(got) != 0 {
		t.Fatalf("no blocks must map to an empty list, not null: %#v", got)
	}
}
