package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var _ datasource.DataSourceWithConfigure = (*dedicatedStorageAvailabilityDataSource)(nil)

// NewDedicatedStorageAvailabilityDataSource returns the phron_dedicated_storage_availability data source.
func NewDedicatedStorageAvailabilityDataSource() datasource.DataSource {
	return &dedicatedStorageAvailabilityDataSource{}
}

type dedicatedStorageAvailabilityDataSource struct{ clients *Clients }

type storageBlockModel struct {
	Key         types.String `tfsdk:"key"`
	UsableBytes types.Int64  `tfsdk:"usable_bytes"`
	Available   types.Int64  `tfsdk:"available"`
}

type dedicatedStorageAvailabilityModel struct {
	WorkspaceID       types.String        `tfsdk:"workspace_id"`
	Location          types.String        `tfsdk:"location"`
	Available         types.Bool          `tfsdk:"available"`
	UnavailableReason types.String        `tfsdk:"unavailable_reason"`
	MaxBytes          types.Int64         `tfsdk:"max_bytes"`
	Blocks            []storageBlockModel `tfsdk:"blocks"`
}

func (d *dedicatedStorageAvailabilityDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dedicated_storage_availability"
}

func (d *dedicatedStorageAvailabilityDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The blocks of dedicated Object Storage that can be bought in a Location now. Pass the key of one block as block to phron_dedicated_storage (with block_count for how many), or to phron_dedicated_storage_blocks to add space to a storage that exists. Blocks differ by Location and change as the platform's capacity there changes, so read them in the same run that buys one.",
		Attributes: map[string]schema.Attribute{
			"workspace_id":       schema.StringAttribute{Optional: true, Description: "The Workspace the storage would belong to. Empty means the Organization's default Workspace."},
			"location":           schema.StringAttribute{Required: true, Description: "The Location id asked about."},
			"available":          schema.BoolAttribute{Computed: true, Description: "Whether dedicated storage can be bought in the Location now."},
			"unavailable_reason": schema.StringAttribute{Computed: true, Description: "Why not, when available is false."},
			"max_bytes":          schema.Int64Attribute{Computed: true, Description: "The usable bytes of every block in blocks together; null when not known."},
			"blocks": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The blocks that can be bought in the Location now, one entry per block, largest first; empty when none can be bought.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"key":          schema.StringAttribute{Computed: true, Description: "Names the block when buying it: pass it as block to phron_dedicated_storage or phron_dedicated_storage_blocks. Stable until the Location's capacity changes."},
					"usable_bytes": schema.Int64Attribute{Computed: true, Description: "The usable bytes of one block: what it reserves for objects after parity. Billed at the storage rate (price_per_gb_hour of phron_dedicated_storage_quote) whether they are filled or not."},
					"available":    schema.Int64Attribute{Computed: true, Description: "How many whole blocks of this block the Location can still sell."},
				}},
			},
		},
	}
}

func (d *dedicatedStorageAvailabilityDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *dedicatedStorageAvailabilityDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m dedicatedStorageAvailabilityModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := d.clients.Storage.GetStorageAvailability(ctx, connect.NewRequest(&phronv1.GetStorageAvailabilityRequest{
		Location:    m.Location.ValueString(),
		Placement:   phronv1.StoragePlacement_STORAGE_PLACEMENT_DEDICATED,
		WorkspaceId: m.WorkspaceID.ValueString(),
	}))
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the blocks of dedicated storage failed", err)
		return
	}
	a := res.Msg
	m.Available = types.BoolValue(a.GetAvailable())
	m.UnavailableReason = types.StringValue(a.GetUnavailableReason())
	m.MaxBytes = types.Int64Null()
	if a.MaxBytes != nil {
		m.MaxBytes = types.Int64Value(a.GetMaxBytes())
	}
	m.Blocks = storageBlocksFrom(a.GetBlocks())
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// storageBlocksFrom maps the API's blocks, in the order it answers them (largest first). No block is an empty list,
// never null.
func storageBlocksFrom(in []*phronv1.StorageBlock) []storageBlockModel {
	out := make([]storageBlockModel, 0, len(in))
	for _, b := range in {
		out = append(out, storageBlockModel{
			Key:         types.StringValue(b.GetKey()),
			UsableBytes: types.Int64Value(b.GetUsableBytes()),
			Available:   types.Int64Value(int64(b.GetAvailable())),
		})
	}
	return out
}
