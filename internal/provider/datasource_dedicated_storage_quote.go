package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var _ datasource.DataSourceWithConfigure = (*dedicatedStorageQuoteDataSource)(nil)

// NewDedicatedStorageQuoteDataSource returns the phron_dedicated_storage_quote data source.
func NewDedicatedStorageQuoteDataSource() datasource.DataSource {
	return &dedicatedStorageQuoteDataSource{}
}

type dedicatedStorageQuoteDataSource struct{ clients *Clients }

type dedicatedStorageQuoteModel struct {
	WorkspaceID       types.String `tfsdk:"workspace_id"`
	Location          types.String `tfsdk:"location"`
	Currency          types.String `tfsdk:"currency"`
	MonthlyFee        types.String `tfsdk:"monthly_fee"`
	HourlyFee         types.String `tfsdk:"hourly_fee"`
	IncludedBytes     types.Int64  `tfsdk:"included_bytes"`
	PricePerGBHour    types.String `tfsdk:"price_per_gb_hour"`
	Available         types.Bool   `tfsdk:"available"`
	UnavailableReason types.String `tfsdk:"unavailable_reason"`
	Limit             types.Int64  `tfsdk:"limit"`
	InUse             types.Int64  `tfsdk:"in_use"`
}

func (d *dedicatedStorageQuoteDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dedicated_storage_quote"
}

func (d *dedicatedStorageQuoteDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "What dedicated Object Storage in a Location costs, whether a block of it can be bought there now, and how many of the Organization's allowed dedicated storages are in use. The monthly fee includes no storage: the space is bought in blocks (see phron_dedicated_storage_availability) and billed at price_per_gb_hour on the reserved bytes. Pass monthly_fee and currency to phron_dedicated_storage as accepted_monthly_fee and accepted_currency.",
		Attributes: map[string]schema.Attribute{
			"workspace_id":       schema.StringAttribute{Optional: true, Description: "The Workspace the storage would belong to; the price is in the currency of the Wallet that pays for it. Empty means the Organization's default Workspace."},
			"location":           schema.StringAttribute{Required: true, Description: "The Location id asked about."},
			"currency":           schema.StringAttribute{Computed: true, Description: "The ISO 4217 code every amount here is in."},
			"monthly_fee":        schema.StringAttribute{Computed: true, Description: "The fee per month of 730 hours, with two decimals, for example \"10.00\". Billed by the hour (hourly_fee). It includes no storage: the space is paid for by the reserved bytes (price_per_gb_hour). Empty while no price in this currency is in force."},
			"hourly_fee":         schema.StringAttribute{Computed: true, Description: "The fee per hour."},
			"included_bytes":     schema.Int64Attribute{Computed: true, Description: "The stored bytes each calendar month includes at no charge; 0 when the price includes none."},
			"price_per_gb_hour":  schema.StringAttribute{Computed: true, Description: "The price per GB (1,000,000,000 bytes) per hour for the reserved bytes of a dedicated storage (the usable bytes of the blocks it has bought), whether they are filled or not, to two significant figures. Requests and data transfer cost what they cost on shared storage."},
			"available":          schema.BoolAttribute{Computed: true, Description: "Whether a block of dedicated storage can be bought in the Location now."},
			"unavailable_reason": schema.StringAttribute{Computed: true, Description: "Why not, when available is false."},
			"limit":              schema.Int64Attribute{Computed: true, Description: "How many dedicated storages the Organization may have."},
			"in_use":             schema.Int64Attribute{Computed: true, Description: "How many it has, in every Workspace."},
		},
	}
}

func (d *dedicatedStorageQuoteDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *dedicatedStorageQuoteDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m dedicatedStorageQuoteModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := d.clients.Storage.QuoteDedicatedHive(ctx, connect.NewRequest(&phronv1.QuoteDedicatedHiveRequest{
		WorkspaceId: m.WorkspaceID.ValueString(),
		Location:    m.Location.ValueString(),
	}))
	if err != nil {
		addErr(&resp.Diagnostics, "Quoting dedicated storage failed", err)
		return
	}
	q := res.Msg
	m.Currency = types.StringValue(q.GetCurrency())
	m.MonthlyFee = types.StringValue(q.GetMonthlyFee())
	m.HourlyFee = types.StringValue(q.GetHourlyFee())
	m.IncludedBytes = types.Int64Value(q.GetIncludedBytes())
	m.PricePerGBHour = types.StringValue(q.GetPricePerGbHour())
	m.Available = types.BoolValue(q.GetAvailable())
	m.UnavailableReason = types.StringValue(q.GetUnavailableReason())
	m.Limit = types.Int64Value(int64(q.GetLimit()))
	m.InUse = types.Int64Value(int64(q.GetInUse()))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
