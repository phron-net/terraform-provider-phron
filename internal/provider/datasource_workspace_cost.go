package provider

import (
	"context"
	"fmt"
	"regexp"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var _ datasource.DataSourceWithConfigure = (*workspaceCostDataSource)(nil)

// NewWorkspaceCostDataSource returns the phron_workspace_cost data source.
func NewWorkspaceCostDataSource() datasource.DataSource { return &workspaceCostDataSource{} }

type workspaceCostDataSource struct{ clients *Clients }

// workspaceCostLineModel is one day's cost of one Service.
type workspaceCostLineModel struct {
	Date              types.String `tfsdk:"date"`
	Service           types.String `tfsdk:"service"`
	Currency          types.String `tfsdk:"currency"`
	Amount            types.String `tfsdk:"amount"`
	Discount          types.String `tfsdk:"discount"`
	PromotionalCredit types.String `tfsdk:"promotional_credit"`
	Provisional       types.Bool   `tfsdk:"provisional"`
}

type workspaceCostModel struct {
	ID                 types.String             `tfsdk:"id"`
	WorkspaceID        types.String             `tfsdk:"workspace_id"`
	FromDate           types.String             `tfsdk:"from_date"`
	ToDate             types.String             `tfsdk:"to_date"`
	NewestUsageMissing types.Bool               `tfsdk:"newest_usage_missing"`
	Lines              []workspaceCostLineModel `tfsdk:"lines"`
}

func (d *workspaceCostDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workspace_cost"
}

func (d *workspaceCostDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	dateValidator := stringvalidator.RegexMatches(regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`), "must be a date written YYYY-MM-DD")
	resp.Schema = schema.Schema{
		Description: "What one Workspace cost, per UTC day and per Service, from `from_date` to `to_date` (both included, at most 366 days). " +
			"Amounts are before tax, as decimal strings, in the currency of the billing account that paid. A day and Service with no cost has no line. " +
			"`newest_usage_missing` is true when the newest usage could not be read: its provisional lines are then missing.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "The Workspace id, the first day and the last day, joined with \"/\"."},
			"workspace_id": schema.StringAttribute{
				Required:    true,
				Description: "The Workspace to read.",
			},
			"from_date": schema.StringAttribute{
				Required:    true,
				Description: "The first UTC day, written \"YYYY-MM-DD\".",
				Validators:  []validator.String{dateValidator},
			},
			"to_date": schema.StringAttribute{
				Required:    true,
				Description: "The last UTC day, written \"YYYY-MM-DD\", included.",
				Validators:  []validator.String{dateValidator},
			},
			"newest_usage_missing": schema.BoolAttribute{
				Computed:    true,
				Description: "True when the newest usage could not be read, so the provisional lines are missing and the lines cover only final usage.",
			},
			"lines": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The cost of one Service on one day, in date order. A day and Service can have two lines: a final one and a provisional one.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"date":               schema.StringAttribute{Computed: true, Description: "The UTC day, \"YYYY-MM-DD\"."},
						"service":            schema.StringAttribute{Computed: true, Description: "The Service: \"servers\", \"object_storage\", \"image\", \"file_system\", \"load_balancer\", \"llm\", or \"unspecified\" for a Service this provider does not name yet."},
						"currency":           schema.StringAttribute{Computed: true, Description: "The ISO 4217 code of the amounts."},
						"amount":             schema.StringAttribute{Computed: true, Description: "The price of the usage before any discount, credit or tax, as a decimal."},
						"discount":           schema.StringAttribute{Computed: true, Description: "The discount taken off amount."},
						"promotional_credit": schema.StringAttribute{Computed: true, Description: "The promotional credit taken off amount less discount."},
						"provisional":        schema.BoolAttribute{Computed: true, Description: "True for usage not yet final: it can still change. A final line does not change."},
					},
				},
			},
		},
	}
}

func (d *workspaceCostDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

func (d *workspaceCostDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m workspaceCostModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var res *phronv1.GetWorkspaceCostResponse
	err := retryUnavailable(ctx, func() error {
		out, err := d.clients.Workspace.GetWorkspaceCost(ctx, connect.NewRequest(&phronv1.GetWorkspaceCostRequest{
			WorkspaceId: m.WorkspaceID.ValueString(),
			FromDate:    m.FromDate.ValueString(),
			ToDate:      m.ToDate.ValueString(),
		}))
		if err != nil {
			return err
		}
		res = out.Msg
		return nil
	})
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Workspace cost failed", err)
		return
	}
	m.ID = types.StringValue(fmt.Sprintf("%s/%s/%s", m.WorkspaceID.ValueString(), m.FromDate.ValueString(), m.ToDate.ValueString()))
	m.NewestUsageMissing = types.BoolValue(res.GetNewestUsageMissing())
	m.Lines = make([]workspaceCostLineModel, 0, len(res.GetLines()))
	for _, l := range res.GetLines() {
		m.Lines = append(m.Lines, workspaceCostLineModel{
			Date:              types.StringValue(l.GetDate()),
			Service:           types.StringValue(enumWord("COST_SERVICE_", l.GetService().String())),
			Currency:          types.StringValue(l.GetCurrency()),
			Amount:            types.StringValue(l.GetAmount()),
			Discount:          types.StringValue(l.GetDiscount()),
			PromotionalCredit: types.StringValue(l.GetPromotionalCredit()),
			Provisional:       types.BoolValue(l.GetProvisional()),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
