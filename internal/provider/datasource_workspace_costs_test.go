package provider

import (
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

const (
	workspaceCostsAddr = "data.phron_workspace_costs.nov"
	workspaceCostAddr  = "data.phron_workspace_cost.nov"
)

// The month's cost is read through every page (one Workspace a page here), so both Workspaces are listed; the totals,
// the rating instant and the Service names come from the same answer.
func TestPlanApplyWorkspaceCosts(t *testing.T) {
	ws := newFakeWorkspaceService()
	ws.pageCap = 1
	ws.ratedThrough = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	ws.monthCosts = map[string][]*phronv1.WorkspaceMonthCost{
		"2026-11": {
			{
				WorkspaceId:       "ws-default",
				Name:              "Default Workspace",
				Currency:          "EUR",
				Amount:            "12.34",
				Discount:          "0.00",
				PromotionalCredit: "0.00",
				Services: []*phronv1.WorkspaceServiceCost{
					{Service: phronv1.CostService_COST_SERVICE_SERVERS, Amount: "10.00", Discount: "0.00", PromotionalCredit: "0.00"},
					{Service: phronv1.CostService_COST_SERVICE_OBJECT_STORAGE, Amount: "2.34", Discount: "0.00", PromotionalCredit: "0.00", Provisional: true},
				},
			},
			{
				WorkspaceId:       "ws-2",
				Name:              "eu",
				ExternalRef:       "cust-1",
				Deleted:           true,
				Currency:          "EUR",
				Amount:            "5.00",
				Discount:          "0.00",
				PromotionalCredit: "1.00",
				Services: []*phronv1.WorkspaceServiceCost{
					{Service: phronv1.CostService_COST_SERVICE_SERVERS, Amount: "5.00", Discount: "0.00", PromotionalCredit: "1.00"},
				},
			},
		},
	}
	ws.monthTotals = map[string][]*phronv1.OrganizationCostTotal{
		"2026-11": {{Currency: "EUR", Amount: "17.34", Discount: "0.00", PromotionalCredit: "1.00"}},
	}
	unitTest(t, testAPI{Workspace: ws}, resource.TestStep{
		Config: `
data "phron_workspace_costs" "nov" {
  month = "2026-11"
}
`,
		Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(workspaceCostsAddr, "id", "2026-11"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "month_complete", "false"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "rated_through", "2026-12-16T09:00:00Z"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "totals.#", "1"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "totals.0.currency", "EUR"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "totals.0.amount", "17.34"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.#", "2"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.0.workspace_id", "ws-default"),
			resource.TestCheckNoResourceAttr(workspaceCostsAddr, "workspaces.0.external_ref"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.0.services.#", "2"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.0.services.0.service", "servers"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.0.services.0.amount", "10.00"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.0.services.1.service", "object_storage"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.0.services.1.provisional", "true"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.1.external_ref", "cust-1"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.1.deleted", "true"),
			resource.TestCheckResourceAttr(workspaceCostsAddr, "workspaces.1.promotional_credit", "1.00"),
		),
	})
}

// A month that is not written YYYY-MM is refused when the configuration is validated.
func TestPlanApplyWorkspaceCostsBadMonth(t *testing.T) {
	unitTest(t, testAPI{Workspace: newFakeWorkspaceService()}, resource.TestStep{
		Config: `
data "phron_workspace_costs" "bad" {
  month = "2026-13"
}
`,
		ExpectError: regexp.MustCompile(`must be a month written YYYY-MM`),
	})
}

// One Workspace's cost reads the day lines inside the range, both days included; a Workspace of another Organization
// (here, one that does not exist) answers the API's not_found text unchanged.
func TestPlanApplyWorkspaceCost(t *testing.T) {
	ws := newFakeWorkspaceService()
	ws.dayLines = map[string][]*phronv1.WorkspaceCostLine{
		"ws-default": {
			{Date: "2026-11-01", Service: phronv1.CostService_COST_SERVICE_SERVERS, Currency: "EUR", Amount: "0.40", Discount: "0.00", PromotionalCredit: "0.00"},
			{Date: "2026-11-02", Service: phronv1.CostService_COST_SERVICE_SERVERS, Currency: "EUR", Amount: "0.41", Discount: "0.00", PromotionalCredit: "0.00", Provisional: true},
			{Date: "2026-12-01", Service: phronv1.CostService_COST_SERVICE_SERVERS, Currency: "EUR", Amount: "9.99", Discount: "0.00", PromotionalCredit: "0.00"},
		},
	}
	unitTest(t, testAPI{Workspace: ws},
		resource.TestStep{
			Config: `
data "phron_workspace_cost" "nov" {
  workspace_id = "ws-default"
  from_date    = "2026-11-01"
  to_date      = "2026-11-30"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(workspaceCostAddr, "id", "ws-default/2026-11-01/2026-11-30"),
				resource.TestCheckResourceAttr(workspaceCostAddr, "newest_usage_missing", "false"),
				resource.TestCheckResourceAttr(workspaceCostAddr, "lines.#", "2"),
				resource.TestCheckResourceAttr(workspaceCostAddr, "lines.0.date", "2026-11-01"),
				resource.TestCheckResourceAttr(workspaceCostAddr, "lines.0.service", "servers"),
				resource.TestCheckResourceAttr(workspaceCostAddr, "lines.0.amount", "0.40"),
				resource.TestCheckResourceAttr(workspaceCostAddr, "lines.1.provisional", "true"),
			),
		},
	)
	unitTest(t, testAPI{Workspace: newFakeWorkspaceService()}, resource.TestStep{
		Config: `
data "phron_workspace_cost" "missing" {
  workspace_id = "ws-nobody"
  from_date    = "2026-11-01"
  to_date      = "2026-11-30"
}
`,
		ExpectError: regexp.MustCompile(`not_found: no Workspace "ws-nobody"`),
	})
}
