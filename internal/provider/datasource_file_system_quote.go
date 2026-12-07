package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var _ datasource.DataSourceWithConfigure = (*fileSystemQuoteDataSource)(nil)

// NewFileSystemQuoteDataSource returns the phron_file_system_quote data source.
func NewFileSystemQuoteDataSource() datasource.DataSource {
	return &fileSystemQuoteDataSource{}
}

type fileSystemQuoteDataSource struct{ clients *Clients }

type fileSystemQuoteModel struct {
	WorkspaceID               types.String `tfsdk:"workspace_id"`
	Location                  types.String `tfsdk:"location"`
	CacheSizeGiB              types.Int64  `tfsdk:"cache_size_gib"`
	FileSystemID              types.String `tfsdk:"file_system_id"`
	Currency                  types.String `tfsdk:"currency"`
	HourlyPrice               types.String `tfsdk:"hourly_price"`
	CacheGiBHourlyPrice       types.String `tfsdk:"cache_gib_hourly_price"`
	FileSystemHourlyPrice     types.String `tfsdk:"file_system_hourly_price"`
	OperationsPricePerMillion types.String `tfsdk:"operations_price_per_million"`
	FreeOperationsPerMonth    types.Int64  `tfsdk:"free_operations_per_month"`
	Available                 types.Bool   `tfsdk:"available"`
	UnavailableReason         types.String `tfsdk:"unavailable_reason"`
	InUse                     types.Int64  `tfsdk:"in_use"`
	Limit                     types.Int64  `tfsdk:"limit"`
}

func (d *fileSystemQuoteDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_file_system_quote"
}

func (d *fileSystemQuoteDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The price of a File System's cache at a size, in the currency of the Workspace's paying Wallet, and whether a File System of that size can be created (or resized to) now. " +
			"Pass `hourly_price` as `accepted_hourly_price` of `phron_file_system`: the plan then shows the price, and the create or the resize is refused when the price has changed by the time it runs. " +
			"Give `location` for a new File System, or `file_system_id` for a resize of an existing one.",
		Attributes: map[string]schema.Attribute{
			"workspace_id": schema.StringAttribute{Optional: true, Description: "The Workspace the File System belongs to; the price is in the currency of the Wallet that pays for it. Leave it out for the Organization's default Workspace."},
			"location":     schema.StringAttribute{Optional: true, Description: "The Location id of a new File System (`fsn1` or `hel1`). Required unless file_system_id is set."},
			"cache_size_gib": schema.Int64Attribute{Required: true,
				Description: "The cache size asked about, in GiB: 50 to 2040 in steps of 10, or 2048."},
			"file_system_id": schema.StringAttribute{Optional: true, Description: "A File System (`phron_file_system.id`) to price a resize of. Its Workspace and Location then apply."},
			"currency":       schema.StringAttribute{Computed: true, Description: "The ISO 4217 code every amount here is in."},
			"hourly_price":   schema.StringAttribute{Computed: true, Description: "What one hour of the File System costs at this size, before operations above the monthly allowance. Pass it as `accepted_hourly_price`."},
			"cache_gib_hourly_price": schema.StringAttribute{Computed: true,
				Description: "The hourly charge of one GiB of cache, so any size can be priced."},
			"file_system_hourly_price": schema.StringAttribute{Computed: true,
				Description: "The hourly charge for the File System itself, on top of its cache. It may be \"0\"."},
			"operations_price_per_million": schema.StringAttribute{Computed: true,
				Description: "The price of one million file operations above the monthly allowance."},
			"free_operations_per_month": schema.Int64Attribute{Computed: true,
				Description: "The file operations included each calendar month at no charge."},
			"available": schema.BoolAttribute{Computed: true,
				Description: "Whether a File System of this size can be created, or resized to it, now."},
			"unavailable_reason": schema.StringAttribute{Computed: true,
				Description: "Why not, in words for the customer, when available is false."},
			"in_use": schema.Int64Attribute{Computed: true,
				Description: "How many File Systems the Workspace has (not deleted)."},
			"limit": schema.Int64Attribute{Computed: true,
				Description: "How many File Systems the Workspace may have."},
		},
	}
}

func (d *fileSystemQuoteDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *fileSystemQuoteDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m fileSystemQuoteModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.Location.IsNull() && m.FileSystemID.IsNull() {
		resp.Diagnostics.AddError("Missing location",
			"Set location (for a new File System) or file_system_id (to price a resize of one).")
		return
	}
	var q *phronv1.QuoteFileSystemResponse
	err := retryUnavailable(ctx, func() error {
		res, err := d.clients.FileSystem.QuoteFileSystem(ctx, connect.NewRequest(&phronv1.QuoteFileSystemRequest{
			WorkspaceId:  m.WorkspaceID.ValueString(),
			Location:     m.Location.ValueString(),
			CacheSizeGib: int32(m.CacheSizeGiB.ValueInt64()),
			FileSystemId: m.FileSystemID.ValueString(),
		}))
		if err != nil {
			return err
		}
		q = res.Msg
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Quoting the File System failed", err)
		return
	}
	p := q.GetPrice()
	m.Currency = types.StringValue(p.GetCurrency())
	m.HourlyPrice = types.StringValue(p.GetHourlyPrice())
	m.CacheGiBHourlyPrice = types.StringValue(p.GetCacheGibHourlyPrice())
	m.FileSystemHourlyPrice = types.StringValue(p.GetFileSystemHourlyPrice())
	m.OperationsPricePerMillion = types.StringValue(p.GetOperationsPricePerMillion())
	m.FreeOperationsPerMonth = types.Int64Value(p.GetFreeOperationsPerMonth())
	m.Available = types.BoolValue(q.GetAvailable())
	m.UnavailableReason = types.StringValue(q.GetUnavailableReason())
	m.InUse = types.Int64Value(int64(q.GetInUse()))
	m.Limit = types.Int64Value(int64(q.GetLimit()))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
