package provider

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

func configureData(req datasource.ConfigureRequest, resp *datasource.ConfigureResponse, dst **Clients) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	*dst = c
}

// ---- phron_locations ----

var _ datasource.DataSourceWithConfigure = (*locationsDataSource)(nil)

// NewLocationsDataSource returns the phron_locations data source.
func NewLocationsDataSource() datasource.DataSource { return &locationsDataSource{} }

type locationsDataSource struct{ clients *Clients }

type locationModel struct {
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	Country           types.String `tfsdk:"country"`
	Available         types.Bool   `tfsdk:"available"`
	UnavailableReason types.String `tfsdk:"unavailable_reason"`
}

type locationsModel struct {
	ID        types.String    `tfsdk:"id"`
	Locations []locationModel `tfsdk:"locations"`
}

func locationAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":                 schema.StringAttribute{Computed: true, Description: "The Location id, as resources take it in `location`."},
		"name":               schema.StringAttribute{Computed: true, Description: "The city."},
		"country":            schema.StringAttribute{Computed: true, Description: "The country."},
		"available":          schema.BoolAttribute{Computed: true, Description: "Whether something new can be created there now."},
		"unavailable_reason": schema.StringAttribute{Computed: true, Description: "Why not, when available is false."},
	}
}

func locationsFrom(in []*phronv1.Location) []locationModel {
	out := make([]locationModel, 0, len(in))
	for _, l := range in {
		out = append(out, locationModel{
			ID:                types.StringValue(l.GetId()),
			Name:              types.StringValue(l.GetName()),
			Country:           types.StringValue(l.GetCountry()),
			Available:         types.BoolValue(l.GetAvailable()),
			UnavailableReason: types.StringValue(l.GetUnavailableReason()),
		})
	}
	return out
}

func (d *locationsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_locations"
}

func (d *locationsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The Locations a Server can live in, each with whether new Servers can be created there now.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Always \"locations\"."},
			"locations": schema.ListNestedAttribute{
				Computed:     true,
				Description:  "Every Location, offered or not.",
				NestedObject: schema.NestedAttributeObject{Attributes: locationAttrs()},
			},
		},
	}
}

func (d *locationsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *locationsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	res, err := d.clients.Server.ListServerLocations(ctx, connect.NewRequest(&phronv1.ListServerLocationsRequest{}))
	if err != nil {
		addErr(&resp.Diagnostics, "Listing Locations failed", err)
		return
	}
	m := locationsModel{ID: types.StringValue("locations"), Locations: locationsFrom(res.Msg.GetLocations())}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---- phron_operating_systems ----

var _ datasource.DataSourceWithConfigure = (*operatingSystemsDataSource)(nil)

// NewOperatingSystemsDataSource returns the phron_operating_systems data source.
func NewOperatingSystemsDataSource() datasource.DataSource { return &operatingSystemsDataSource{} }

type operatingSystemsDataSource struct{ clients *Clients }

type operatingSystemModel struct {
	ID          types.String `tfsdk:"id"`
	DisplayName types.String `tfsdk:"display_name"`
	MinDiskGiB  types.Int64  `tfsdk:"min_disk_gib"`
	LoginUser   types.String `tfsdk:"login_user"`
}

type operatingSystemsModel struct {
	ID               types.String           `tfsdk:"id"`
	OperatingSystems []operatingSystemModel `tfsdk:"operating_systems"`
}

func (d *operatingSystemsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_operating_systems"
}

func (d *operatingSystemsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The Operating Systems a new Server can be created from.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Always \"operating_systems\"."},
			"operating_systems": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The available Operating Systems.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":           schema.StringAttribute{Computed: true, Description: "The id, as phron_server takes it in `operating_system_id`."},
					"display_name": schema.StringAttribute{Computed: true, Description: "The name for display."},
					"min_disk_gib": schema.Int64Attribute{Computed: true, Description: "The smallest disk, in GiB, a Server of this Operating System needs."},
					"login_user":   schema.StringAttribute{Computed: true, Description: "The user name to ssh in as."},
				}},
			},
		},
	}
}

func (d *operatingSystemsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *operatingSystemsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	res, err := d.clients.Server.ListOperatingSystems(ctx, connect.NewRequest(&phronv1.ListOperatingSystemsRequest{}))
	if err != nil {
		addErr(&resp.Diagnostics, "Listing Operating Systems failed", err)
		return
	}
	m := operatingSystemsModel{ID: types.StringValue("operating_systems"), OperatingSystems: []operatingSystemModel{}}
	for _, os := range res.Msg.GetOperatingSystems() {
		m.OperatingSystems = append(m.OperatingSystems, operatingSystemModel{
			ID:          types.StringValue(os.GetId()),
			DisplayName: types.StringValue(os.GetDisplayName()),
			MinDiskGiB:  types.Int64Value(int64(os.GetMinDiskGib())),
			LoginUser:   types.StringValue(os.GetLoginUser()),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---- phron_server_quote ----

var _ datasource.DataSourceWithConfigure = (*serverQuoteDataSource)(nil)

// NewServerQuoteDataSource returns the phron_server_quote data source.
func NewServerQuoteDataSource() datasource.DataSource { return &serverQuoteDataSource{} }

type serverQuoteDataSource struct{ clients *Clients }

// ownPrefixComingBackAttrTypes is the nested own_prefix_coming_back attribute of phron_server_quote.
var ownPrefixComingBackAttrTypes = map[string]attr.Type{"prefix": types.StringType, "comes_back_until": types.StringType}

type serverQuoteModel struct {
	ID                             types.String `tfsdk:"id"`
	Tier                           types.String `tfsdk:"tier"`
	VCPUs                          types.Int64  `tfsdk:"vcpus"`
	MemoryGiB                      types.Int64  `tfsdk:"memory_gib"`
	DiskGiB                        types.Int64  `tfsdk:"disk_gib"`
	Location                       types.String `tfsdk:"location"`
	OperatingSystemID              types.String `tfsdk:"operating_system_id"`
	SeriesCode                     types.String `tfsdk:"series_code"`
	WorkspaceID                    types.String `tfsdk:"workspace_id"`
	Currency                       types.String `tfsdk:"currency"`
	HourlyPrice                    types.String `tfsdk:"hourly_price"`
	ScheduledDiskBackupHourlyPrice types.String `tfsdk:"scheduled_disk_backup_hourly_price"`
	OwnPrefix                      types.Bool   `tfsdk:"own_prefix"`
	OwnPrefixEligible              types.Bool   `tfsdk:"own_prefix_eligible"`
	OwnPrefixHourlyPrice           types.String `tfsdk:"own_prefix_hourly_price"`
	OwnPrefixComingBack            types.Object `tfsdk:"own_prefix_coming_back"`
	OwnPrefixSwitchPrice           types.String `tfsdk:"own_prefix_switch_price"`
	ServerFeeHourlyPrice           types.String `tfsdk:"server_fee_hourly_price"`
	Uplink                         types.String `tfsdk:"uplink"`
	UplinkHourlyPrice              types.String `tfsdk:"uplink_hourly_price"`
	Uplink10GAvailable             types.Bool   `tfsdk:"uplink_10g_available"`
	Available                      types.Bool   `tfsdk:"available"`
	UnavailableReason              types.String `tfsdk:"unavailable_reason"`
	Problems                       types.List   `tfsdk:"problems"`
	ExtraDiskGiB                   types.List   `tfsdk:"extra_disk_gib"`
	ExtraDisksOffered              types.Bool   `tfsdk:"extra_disks_offered"`
}

func (d *serverQuoteDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_quote"
}

func (d *serverQuoteDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Checks a Server size against the size rules in effect and prices it. A size that breaks a rule is an answer (problems), not an error.",
		Attributes: map[string]schema.Attribute{
			"id":                                 schema.StringAttribute{Computed: true, Description: "A description of the quoted size."},
			"tier":                               schema.StringAttribute{Optional: true, Description: "\"shared\" (default), \"dedicated\" or \"lite\"."},
			"vcpus":                              schema.Int64Attribute{Required: true, Description: "Number of vCPUs."},
			"memory_gib":                         schema.Int64Attribute{Required: true, Description: "Memory in GiB. It must be an amount the series sells for the vCPUs, a range or fixed figures (the console's create page and the pricing listing show them)."},
			"disk_gib":                           schema.Int64Attribute{Required: true, Description: "Disk in GiB."},
			"location":                           schema.StringAttribute{Optional: true, Description: "The Location id; when empty, available is false."},
			"operating_system_id":                schema.StringAttribute{Optional: true, Description: "Also check the size against this Operating System's minimum disk."},
			"series_code":                        schema.StringAttribute{Optional: true, Description: "The Server series the price and availability are answered for (availability needs location); empty means the standard series, \"I-SPR\". An error for a code that is not a series in the Location or one that does not allow the tier."},
			"workspace_id":                       schema.StringAttribute{Optional: true, Description: "The Workspace the Server would belong to: prices are in the currency of the Wallet that pays for it. Empty means the Organization's default Workspace."},
			"currency":                           schema.StringAttribute{Computed: true, Description: "The ISO 4217 code the prices are in: the currency of the Wallet that pays for the Workspace."},
			"hourly_price":                       schema.StringAttribute{Computed: true, Description: "The hourly price as a decimal string in the currency attribute; empty when problems is not empty."},
			"scheduled_disk_backup_hourly_price": schema.StringAttribute{Computed: true, Description: "The hourly price of scheduled disk backups in the currency attribute."},
			"own_prefix":                         schema.BoolAttribute{Optional: true, Description: "Quote the Server with its own IPv6 /64 bought (the own_prefix argument of phron_server): hourly_price then includes own_prefix_hourly_price. A currency with no rate for an own /64 is answered in problems."},
			"own_prefix_eligible":                schema.BoolAttribute{Computed: true, Description: "Whether this size may buy its own /64 (the currency has a rate for one), whatever own_prefix says."},
			"own_prefix_hourly_price":            schema.StringAttribute{Computed: true, Description: "The own /64's part of hourly_price in the currency attribute; \"0\" for a quote without one."},
			"own_prefix_switch_price":            schema.StringAttribute{Computed: true, Description: "The one-time switch fee of a fresh own /64 (fresh_own_prefix of phron_server), in the currency attribute, charged once to the Workspace. Empty while the platform prices no switch for the currency. A fresh purchase is not made with a commitment."},
			"own_prefix_coming_back": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "The own /64 that a Server with own_prefix = true would take back in the Location: the most recently released /64 of the Organization's pool there, which a plain purchase takes back free. Null while the pool is empty. Answered whatever own_prefix says.",
				Attributes: map[string]schema.Attribute{
					"prefix":           schema.StringAttribute{Computed: true, Description: "The /64 in CIDR form."},
					"comes_back_until": schema.StringAttribute{Computed: true, Description: "When the /64 stops coming back to the Organization, as RFC 3339 in UTC: ten days after the Server let it go. After it the /64 may go to another customer."},
				},
			},
			"server_fee_hourly_price": schema.StringAttribute{Computed: true, Description: "The Dedicated Server fee's part of hourly_price in the currency attribute: an hourly fee per Dedicated Server of a series that has one, the same at every size, which a commitment does not cover; \"0\" for a Shared or Lite Server."},
			"available":               schema.BoolAttribute{Computed: true, Description: "Whether a Server of this size can be created now in the Location."},
			"unavailable_reason":      schema.StringAttribute{Computed: true, Description: "Why not, when available is false."},
			"uplink": schema.StringAttribute{
				Optional: true,
				Validators: []validator.String{
					stringvalidator.OneOf("1gbps", "10gbps"),
				},
				Description: "The uplink tier quoted, as the uplink argument of phron_server: \"1gbps\" (default) or \"10gbps\". uplink_hourly_price is the tier's fee and uplink_10g_available says whether the 10gbps uplink can be had.",
			},
			"uplink_hourly_price":  schema.StringAttribute{Computed: true, Description: "The uplink tier's part of hourly_price in the currency attribute: the 10gbps fee, which comes from the price list; \"0\" on 1gbps. 10gbps includes 4 TB of outbound traffic a month, 1gbps 1 TB."},
			"uplink_10g_available": schema.BoolAttribute{Computed: true, Description: "Whether a Server of this size could be created now on the 10gbps uplink in the Location asked for, whatever uplink says; false when no location is given."},
			"problems":             schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Size rules the size breaks, as \"field: reason\"."},
			"extra_disk_gib":       schema.ListAttribute{Optional: true, ElementType: types.Int64Type, Description: "Quote the Server with extra disks of these sizes in GiB (the extra_disk_gib argument of phron_server): hourly_price includes them, and available says whether there is room for them too."},
			"extra_disks_offered":  schema.BoolAttribute{Computed: true, Description: "Whether a Server of this series and size can have extra disks."},
		},
	}
}

func (d *serverQuoteDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *serverQuoteDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m serverQuoteModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	uplink, err := uplinkToProto(m.Uplink.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid uplink", err.Error())
		return
	}
	size, err := serverSize(m.Tier, m.VCPUs, m.MemoryGiB, m.DiskGiB)
	if err != nil {
		resp.Diagnostics.AddError("Invalid tier", err.Error())
		return
	}
	q := &phronv1.QuoteServerRequest{
		Size:        size,
		Location:    m.Location.ValueString(),
		SeriesCode:  m.SeriesCode.ValueString(),
		WorkspaceId: m.WorkspaceID.ValueString(),
		OwnPrefix:   m.OwnPrefix.ValueBool(),
		Uplink:      uplink,
	}
	if !m.OperatingSystemID.IsNull() {
		os := m.OperatingSystemID.ValueString()
		q.OperatingSystemId = &os
	}
	if !m.ExtraDiskGiB.IsNull() {
		if q.ExtraDiskGib, err = gibsOf(ctx, m.ExtraDiskGiB); err != nil {
			addErr(&resp.Diagnostics, "Quoting the Server failed", err)
			return
		}
	}
	res, err := d.clients.Server.QuoteServer(ctx, connect.NewRequest(q))
	if err != nil {
		addErr(&resp.Diagnostics, "Quoting the Server failed", err)
		return
	}
	out := res.Msg
	m.ID = types.StringValue(fmt.Sprintf("%s/%d/%d/%d/%s", tierFromProto(size.GetTier()), q.Size.Vcpus, q.Size.MemoryGib, q.Size.DiskGib, q.Location))
	m.Currency = types.StringValue(out.GetCurrency())
	m.HourlyPrice = types.StringValue(out.GetPrice().GetHourlyPrice())
	m.ScheduledDiskBackupHourlyPrice = types.StringValue(out.GetPrice().GetScheduledDiskBackupHourlyPrice())
	m.OwnPrefixEligible = types.BoolValue(out.GetOwnPrefixEligible())
	m.OwnPrefixHourlyPrice = types.StringValue(out.GetPrice().GetOwnPrefixHourlyPrice())
	m.OwnPrefixComingBack = ownPrefixComingBackValue(out.GetOwnPrefixComingBack())
	m.OwnPrefixSwitchPrice = types.StringValue(out.GetOwnPrefixSwitchPrice())
	m.ServerFeeHourlyPrice = types.StringValue(out.GetPrice().GetServerFeeHourlyPrice())
	m.UplinkHourlyPrice = types.StringValue(out.GetPrice().GetUplinkHourlyPrice())
	m.Uplink10GAvailable = types.BoolValue(out.GetUplink_10GAvailable())
	m.Available = types.BoolValue(out.GetAvailable())
	m.UnavailableReason = types.StringValue(out.GetUnavailableReason())
	problems := make([]attr.Value, 0, len(out.GetProblems()))
	for _, p := range out.GetProblems() {
		problems = append(problems, types.StringValue(p.GetField()+": "+p.GetReason()))
	}
	m.Problems = types.ListValueMust(types.StringType, problems)
	m.ExtraDisksOffered = types.BoolValue(out.GetExtraDisksOffered())
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ownPrefixComingBackValue is the own /64 a purchase takes back as the nested attribute; null when the answer names none.
func ownPrefixComingBackValue(c *phronv1.OwnPrefixComingBack) types.Object {
	if c == nil {
		return types.ObjectNull(ownPrefixComingBackAttrTypes)
	}
	return types.ObjectValueMust(ownPrefixComingBackAttrTypes, map[string]attr.Value{
		"prefix":           types.StringValue(c.GetPrefix()),
		"comes_back_until": types.StringValue(rfc3339(c.GetComesBackUntil())),
	})
}

// ---- phron_storage_overview ----

var _ datasource.DataSourceWithConfigure = (*storageOverviewDataSource)(nil)

// NewStorageOverviewDataSource returns the phron_storage_overview data source.
func NewStorageOverviewDataSource() datasource.DataSource { return &storageOverviewDataSource{} }

type storageOverviewDataSource struct{ clients *Clients }

type storageOverviewModel struct {
	ID                 types.String    `tfsdk:"id"`
	WorkspaceID        types.String    `tfsdk:"workspace_id"`
	Location           types.String    `tfsdk:"location"`
	DedicatedStorageID types.String    `tfsdk:"dedicated_storage_id"`
	State              types.String    `tfsdk:"state"`
	EndpointURL        types.String    `tfsdk:"endpoint_url"`
	Region             types.String    `tfsdk:"region"`
	BucketNamePrefix   types.String    `tfsdk:"bucket_name_prefix"`
	StoredBytes        types.Int64     `tfsdk:"stored_bytes"`
	ObjectCount        types.Int64     `tfsdk:"object_count"`
	BucketCount        types.Int64     `tfsdk:"bucket_count"`
	KeyCount           types.Int64     `tfsdk:"key_count"`
	MonthToDateCost    types.String    `tfsdk:"month_to_date_cost"`
	Currency           types.String    `tfsdk:"currency"`
	EgressInternet     types.Int64     `tfsdk:"egress_internet_bytes_this_month"`
	EgressPhron        types.Int64     `tfsdk:"egress_phron_bytes_this_month"`
	EgressFreeGB       types.Int64     `tfsdk:"egress_internet_free_gb"`
	EgressFreeRatio    types.String    `tfsdk:"egress_internet_free_stored_ratio"`
	PricePerGBMonthUSD types.String    `tfsdk:"price_per_gb_month_usd"`
	PricePerGBHour     types.String    `tfsdk:"price_per_gb_hour"`
	WriteRequestsPrice types.String    `tfsdk:"price_per_million_write_requests"`
	ReadRequestsPrice  types.String    `tfsdk:"price_per_million_read_requests"`
	EgressPrice        types.String    `tfsdk:"price_per_tb_egress_internet"`
	PricingCurrency    types.String    `tfsdk:"pricing_currency"`
	Locations          []locationModel `tfsdk:"locations"`
}

func (d *storageOverviewDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_storage_overview"
}

func (d *storageOverviewDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The state, endpoint, usage and price of a Workspace's Object Storage. Safe to read before any storage exists (state \"not_created\").",
		Attributes: map[string]schema.Attribute{
			"id":                                schema.StringAttribute{Computed: true, Description: "The Workspace id the overview describes."},
			"workspace_id":                      schema.StringAttribute{Optional: true, Description: "The Workspace; empty means the Organization's default Workspace."},
			"location":                          schema.StringAttribute{Optional: true, Description: "The Location of the storage, when the Workspace has storage in more than one."},
			"dedicated_storage_id":              schema.StringAttribute{Optional: true, Description: "A dedicated storage (phron_dedicated_storage.id) of the Workspace; unset means its shared storage."},
			"state":                             schema.StringAttribute{Computed: true, Description: "The storage state, for example \"active\" or \"not_created\"."},
			"endpoint_url":                      schema.StringAttribute{Computed: true, Description: "The S3 endpoint; empty until the storage exists."},
			"region":                            schema.StringAttribute{Computed: true, Description: "The S3 signing region."},
			"bucket_name_prefix":                schema.StringAttribute{Computed: true, Description: "The text every bucket name of a shared Cell starts with."},
			"stored_bytes":                      schema.Int64Attribute{Computed: true, Description: "Logical stored bytes (what is billed)."},
			"object_count":                      schema.Int64Attribute{Computed: true, Description: "Number of objects."},
			"bucket_count":                      schema.Int64Attribute{Computed: true, Description: "Number of buckets."},
			"key_count":                         schema.Int64Attribute{Computed: true, Description: "Number of Storage Access Keys."},
			"month_to_date_cost":                schema.StringAttribute{Computed: true, Description: "Storage charges so far this calendar month, in the currency below."},
			"currency":                          schema.StringAttribute{Computed: true, Description: "The ISO 4217 currency of month_to_date_cost."},
			"egress_internet_bytes_this_month":  schema.Int64Attribute{Computed: true, Description: "Bytes sent to the internet this calendar month (UTC), as billing counts them: raw bytes, before the month's free allowance (egress_internet_free_stored_ratio, or egress_internet_free_gb) is applied. Data sent to Phron Servers is not in it (egress_phron_bytes_this_month). Null when this month's figure could not be read from billing (never read as 0)."},
			"egress_phron_bytes_this_month":     schema.Int64Attribute{Computed: true, Description: "Bytes sent to Phron Servers this calendar month (UTC); not charged. Null when this month's figure could not be read from billing."},
			"egress_internet_free_gb":           schema.Int64Attribute{Computed: true, Description: "A fixed amount of data sent to the internet that each UTC calendar month includes at no charge, in decimal GB (1000 is 1 TB); price_per_tb_egress_internet applies only above it. 0 when the month includes no fixed amount, which is also the case while the allowance is a multiple of the stored data (egress_internet_free_stored_ratio)."},
			"egress_internet_free_stored_ratio": schema.StringAttribute{Computed: true, Description: "The free allowance as a multiple of the data stored, as a decimal string (for example \"3\"): each billing account's UTC calendar month includes that many times the average amount of data it stored over the month, and price_per_tb_egress_internet applies only above it. The average is known when the month ends, so the allowance is exact only then. Empty when the allowance is a fixed amount (egress_internet_free_gb) or there is none."},
			"price_per_gb_month_usd":            schema.StringAttribute{Computed: true, Description: "The price per GB-month in the pricing_currency (the _usd name is historical); empty while the Prices in that currency are not available. Kept for existing configurations; use price_per_gb_hour."},
			"price_per_gb_hour":                 schema.StringAttribute{Computed: true, Description: "The price per GB (1,000,000,000 bytes) per hour in the pricing_currency, to two significant figures; empty while the Prices in that currency are not available."},
			"price_per_million_write_requests":  schema.StringAttribute{Computed: true, Description: "The price per million write requests in the pricing_currency."},
			"price_per_million_read_requests":   schema.StringAttribute{Computed: true, Description: "The price per million read requests in the pricing_currency."},
			"price_per_tb_egress_internet":      schema.StringAttribute{Computed: true, Description: "The price per TB (1,000,000,000,000 bytes) of data sent from Object Storage to the internet, in the pricing_currency (data sent to a Phron Server is not charged); empty while the Prices in that currency are not available."},
			"pricing_currency":                  schema.StringAttribute{Computed: true, Description: "The ISO 4217 code every price here is in: the currency of the Wallet that pays for the Organization (USD while no Wallet pays). Can differ from currency, which is the billing currency of the cost so far."},
			"locations": schema.ListNestedAttribute{
				Computed:     true,
				Description:  "Every Location, with whether new storage can be created there now.",
				NestedObject: schema.NestedAttributeObject{Attributes: locationAttrs()},
			},
		},
	}
}

func (d *storageOverviewDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *storageOverviewDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m storageOverviewModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := d.clients.Storage.GetStorageOverview(ctx, connect.NewRequest(&phronv1.GetStorageOverviewRequest{
		WorkspaceId:     m.WorkspaceID.ValueString(),
		Location:        m.Location.ValueString(),
		DedicatedHiveId: m.DedicatedStorageID.ValueString(),
	}))
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the storage overview failed", err)
		return
	}
	o := res.Msg
	m.ID = types.StringValue(o.GetWorkspaceId())
	m.State = types.StringValue(enumWord("STORAGE_STATE_", o.GetState().String()))
	m.EndpointURL = types.StringValue(o.GetEndpointUrl())
	m.Region = types.StringValue(o.GetRegion())
	m.BucketNamePrefix = types.StringValue(o.GetBucketNamePrefix())
	m.StoredBytes = types.Int64Value(o.GetUsage().GetStoredBytes())
	m.ObjectCount = types.Int64Value(o.GetUsage().GetObjectCount())
	m.BucketCount = types.Int64Value(int64(o.GetUsage().GetBucketCount()))
	m.KeyCount = types.Int64Value(int64(o.GetUsage().GetKeyCount()))
	m.MonthToDateCost = types.StringValue(o.GetUsage().GetMonthToDateCostUsd())
	m.Currency = types.StringValue(o.GetUsage().GetCurrency())
	m.EgressInternet, m.EgressPhron = egressFigures(o.GetUsage())
	m.EgressFreeGB = types.Int64Value(int64(o.GetPricing().GetEgressInternetFreeGb()))
	m.EgressFreeRatio = types.StringValue(o.GetPricing().GetEgressInternetFreeStoredRatio())
	m.PricePerGBMonthUSD = types.StringValue(o.GetPricing().GetPricePerGbMonthUsd())
	m.PricePerGBHour = types.StringValue(o.GetPricing().GetPricePerGbHour())
	m.WriteRequestsPrice = types.StringValue(o.GetPricing().GetPricePerMillionWriteRequestsUsd())
	m.ReadRequestsPrice = types.StringValue(o.GetPricing().GetPricePerMillionReadRequestsUsd())
	m.EgressPrice = types.StringValue(o.GetPricing().GetPricePerTbEgressInternet())
	m.PricingCurrency = types.StringValue(o.GetPricing().GetCurrency())
	m.Locations = locationsFrom(o.GetLocations())
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// egressFigures returns the month's egress to the internet and to Phron Servers, both null when the API could not read
// them from billing: a 0 there would read as "nothing sent".
func egressFigures(u *phronv1.StorageUsage) (internet, phron types.Int64) {
	if u == nil || u.GetEgressUnavailable() {
		return types.Int64Null(), types.Int64Null()
	}
	return types.Int64Value(u.GetEgressBytesThisMonth()), types.Int64Value(u.GetEgressPhronBytesThisMonth())
}
