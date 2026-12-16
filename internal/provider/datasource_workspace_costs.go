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

var _ datasource.DataSourceWithConfigure = (*workspaceCostsDataSource)(nil)

// NewWorkspaceCostsDataSource returns the phron_workspace_costs data source.
func NewWorkspaceCostsDataSource() datasource.DataSource { return &workspaceCostsDataSource{} }

type workspaceCostsDataSource struct{ clients *Clients }

// costAmountModel is one currency's amounts: an Organization total.
type costAmountModel struct {
	Currency          types.String `tfsdk:"currency"`
	Amount            types.String `tfsdk:"amount"`
	Discount          types.String `tfsdk:"discount"`
	PromotionalCredit types.String `tfsdk:"promotional_credit"`
}

// serviceCostModel is one Service's amounts within a Workspace's month.
type serviceCostModel struct {
	Service           types.String `tfsdk:"service"`
	Amount            types.String `tfsdk:"amount"`
	Discount          types.String `tfsdk:"discount"`
	PromotionalCredit types.String `tfsdk:"promotional_credit"`
	Provisional       types.Bool   `tfsdk:"provisional"`
}

// workspaceMonthCostModel is one Workspace's cost in the month, in one currency.
type workspaceMonthCostModel struct {
	WorkspaceID       types.String       `tfsdk:"workspace_id"`
	Name              types.String       `tfsdk:"name"`
	ExternalRef       types.String       `tfsdk:"external_ref"`
	Deleted           types.Bool         `tfsdk:"deleted"`
	Currency          types.String       `tfsdk:"currency"`
	Amount            types.String       `tfsdk:"amount"`
	Discount          types.String       `tfsdk:"discount"`
	PromotionalCredit types.String       `tfsdk:"promotional_credit"`
	Provisional       types.Bool         `tfsdk:"provisional"`
	Services          []serviceCostModel `tfsdk:"services"`
}

type workspaceCostsModel struct {
	ID            types.String              `tfsdk:"id"`
	Month         types.String              `tfsdk:"month"`
	RatedThrough  types.String              `tfsdk:"rated_through"`
	MonthComplete types.Bool                `tfsdk:"month_complete"`
	Totals        []costAmountModel         `tfsdk:"totals"`
	Workspaces    []workspaceMonthCostModel `tfsdk:"workspaces"`
}

// maxCostPageSize is the most Workspaces one ListWorkspaceCosts page reads.
const maxCostPageSize = 1000

func (d *workspaceCostsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workspace_costs"
}

// costAmountAttrs are the attributes of an amount in one currency.
func costAmountAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"currency":           schema.StringAttribute{Computed: true, Description: "The ISO 4217 code of the amounts: the currency of the billing account that paid."},
		"amount":             schema.StringAttribute{Computed: true, Description: "The price of the usage before any discount, credit or tax, as a decimal (\"12.34\")."},
		"discount":           schema.StringAttribute{Computed: true, Description: "The discount taken off amount."},
		"promotional_credit": schema.StringAttribute{Computed: true, Description: "The promotional credit taken off amount less discount."},
	}
}

func (d *workspaceCostsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "What every Workspace of the Organization cost in one UTC calendar month, for an invoice run: one line per Workspace and currency, " +
			"deleted Workspaces included, read through every page of the API's list. The lines add up to `totals`. " +
			"Amounts are before tax, as decimal strings. `month_complete` is false for the current month, and an invoice must wait for it to be true; " +
			"`provisional` lines can still change until they are final.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "The month, \"YYYY-MM\"."},
			"month": schema.StringAttribute{
				Required:    true,
				Description: "The UTC calendar month, written \"YYYY-MM\".",
				Validators:  []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`), "must be a month written YYYY-MM")},
			},
			"rated_through": schema.StringAttribute{
				Computed:    true,
				Description: "The instant (RFC 3339, UTC) the usage of the Organization is rated through. Every hour that ended before it is final.",
			},
			"month_complete": schema.BoolAttribute{
				Computed:    true,
				Description: "True once the month has ended and every hour of it is rated: then no line can change. False otherwise: wait for it before invoicing.",
			},
			"totals": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The Organization's totals for the month, one per currency: the sum of the workspaces lines of that currency.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: costAmountAttrs(),
				},
			},
			"workspaces": schema.ListNestedAttribute{
				Computed:    true,
				Description: "One line per Workspace with cost in the month and currency, in the order the Workspaces were created (the default one first).",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"workspace_id": schema.StringAttribute{Computed: true, Description: "The Workspace id."},
						"name":         schema.StringAttribute{Computed: true, Description: "The Workspace's name as it is now, or as it was when it was deleted."},
						"external_ref": schema.StringAttribute{Computed: true, Description: "Your own reference for the Workspace; null when none is set."},
						"deleted":      schema.BoolAttribute{Computed: true, Description: "True when the Workspace has been deleted; its cost in the month is still listed."},
						"currency":     schema.StringAttribute{Computed: true, Description: "The ISO 4217 code of the amounts."},
						"amount":       schema.StringAttribute{Computed: true, Description: "The price of the usage before any discount, credit or tax, as a decimal (\"12.34\")."},
						"discount":     schema.StringAttribute{Computed: true, Description: "The discount taken off amount."},
						"promotional_credit": schema.StringAttribute{Computed: true,
							Description: "The promotional credit taken off amount less discount."},
						"provisional": schema.BoolAttribute{Computed: true, Description: "True when some of the usage is not rated yet, so the amounts can still change."},
						"services": schema.ListNestedAttribute{
							Computed:    true,
							Description: "The amounts by Service, in the API's order. A Service with no cost has no entry.",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"service":            schema.StringAttribute{Computed: true, Description: "The Service: \"servers\", \"object_storage\", \"image\", \"file_system\", \"load_balancer\", \"llm\", or \"unspecified\" for a Service this provider does not name yet."},
									"amount":             schema.StringAttribute{Computed: true, Description: "The price of the Service's usage before any discount, credit or tax, as a decimal."},
									"discount":           schema.StringAttribute{Computed: true, Description: "The discount taken off amount."},
									"promotional_credit": schema.StringAttribute{Computed: true, Description: "The promotional credit taken off amount less discount."},
									"provisional":        schema.BoolAttribute{Computed: true, Description: "True when this Service's usage is not final yet."},
								},
							},
						},
					},
				},
			},
		},
	}
}

func (d *workspaceCostsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	configureData(req, resp, &d.clients)
}

// listAllWorkspaceCosts reads every page of ListWorkspaceCosts for the month, in order. A page token the server
// repeats would never end, so it is an error.
func listAllWorkspaceCosts(ctx context.Context, c *Clients, month string) ([]*phronv1.ListWorkspaceCostsResponse, error) {
	var pages []*phronv1.ListWorkspaceCostsResponse
	seen := map[string]bool{}
	token := ""
	for {
		var page *phronv1.ListWorkspaceCostsResponse
		err := retryUnavailable(ctx, func() error {
			res, err := c.Workspace.ListWorkspaceCosts(ctx, connect.NewRequest(&phronv1.ListWorkspaceCostsRequest{
				Month:     month,
				PageSize:  maxCostPageSize,
				PageToken: token,
			}))
			if err != nil {
				return err
			}
			page = res.Msg
			return nil
		})
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
		next := page.GetNextPageToken()
		if next == "" {
			return pages, nil
		}
		if seen[next] {
			return nil, fmt.Errorf("the API repeated a page token for %s; the cost list cannot be read to its end", month)
		}
		seen[next] = true
		token = next
	}
}

// serviceCostsFrom copies the per-Service amounts of a Workspace's month.
func serviceCostsFrom(in []*phronv1.WorkspaceServiceCost) []serviceCostModel {
	out := make([]serviceCostModel, 0, len(in))
	for _, s := range in {
		out = append(out, serviceCostModel{
			Service:           types.StringValue(enumWord("COST_SERVICE_", s.GetService().String())),
			Amount:            types.StringValue(s.GetAmount()),
			Discount:          types.StringValue(s.GetDiscount()),
			PromotionalCredit: types.StringValue(s.GetPromotionalCredit()),
			Provisional:       types.BoolValue(s.GetProvisional()),
		})
	}
	return out
}

// workspaceMonthCostsFrom copies one page's Workspace lines; an empty external_ref is null, as it is on the resource.
func workspaceMonthCostsFrom(in []*phronv1.WorkspaceMonthCost) []workspaceMonthCostModel {
	out := make([]workspaceMonthCostModel, 0, len(in))
	for _, w := range in {
		m := workspaceMonthCostModel{
			WorkspaceID:       types.StringValue(w.GetWorkspaceId()),
			Name:              types.StringValue(w.GetName()),
			ExternalRef:       types.StringNull(),
			Deleted:           types.BoolValue(w.GetDeleted()),
			Currency:          types.StringValue(w.GetCurrency()),
			Amount:            types.StringValue(w.GetAmount()),
			Discount:          types.StringValue(w.GetDiscount()),
			PromotionalCredit: types.StringValue(w.GetPromotionalCredit()),
			Provisional:       types.BoolValue(w.GetProvisional()),
			Services:          serviceCostsFrom(w.GetServices()),
		}
		if ref := w.GetExternalRef(); ref != "" {
			m.ExternalRef = types.StringValue(ref)
		}
		out = append(out, m)
	}
	return out
}

// costTotalsFrom copies the Organization's totals, one per currency.
func costTotalsFrom(in []*phronv1.OrganizationCostTotal) []costAmountModel {
	out := make([]costAmountModel, 0, len(in))
	for _, t := range in {
		out = append(out, costAmountModel{
			Currency:          types.StringValue(t.GetCurrency()),
			Amount:            types.StringValue(t.GetAmount()),
			Discount:          types.StringValue(t.GetDiscount()),
			PromotionalCredit: types.StringValue(t.GetPromotionalCredit()),
		})
	}
	return out
}

func (d *workspaceCostsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m workspaceCostsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	month := m.Month.ValueString()
	pages, err := listAllWorkspaceCosts(ctx, d.clients, month)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Workspace costs failed", err)
		return
	}
	// The totals, the rating instant and the completeness are the same on every page; the first page carries them.
	first := pages[0]
	m.ID = types.StringValue(month)
	m.RatedThrough = types.StringNull()
	if ts := rfc3339(first.GetRatedThrough()); ts != "" {
		m.RatedThrough = types.StringValue(ts)
	}
	m.MonthComplete = types.BoolValue(first.GetMonthComplete())
	m.Totals = costTotalsFrom(first.GetTotals())
	m.Workspaces = make([]workspaceMonthCostModel, 0)
	for _, page := range pages {
		m.Workspaces = append(m.Workspaces, workspaceMonthCostsFrom(page.GetWorkspaces())...)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
