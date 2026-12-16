package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const workspaceAddr = "phron_workspace.eu"

// workspaceConfig is one phron_workspace named "eu" with the given arguments.
func workspaceConfig(args string) string {
	return fmt.Sprintf("resource \"phron_workspace\" \"eu\" {\n%s\n}\n", args)
}

// A Workspace is created with its limits, renamed with a new external_ref, given vCPU limits, has its external_ref
// cleared, and is imported by id with no change to plan.
func TestPlanApplyWorkspace(t *testing.T) {
	unitTest(t, testAPI{Workspace: newFakeWorkspaceService()},
		resource.TestStep{
			Config: workspaceConfig(`
  name         = "eu"
  external_ref = "cust-1"
  max_servers  = 2`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(workspaceAddr, "slug", "eu"),
				resource.TestCheckResourceAttr(workspaceAddr, "is_default", "false"),
				resource.TestCheckResourceAttr(workspaceAddr, "state", "active"),
				resource.TestCheckResourceAttr(workspaceAddr, "external_ref", "cust-1"),
				resource.TestCheckResourceAttr(workspaceAddr, "max_servers", "2"),
				resource.TestCheckResourceAttr(workspaceAddr, "max_vcpus", "0"),
			),
		},
		resource.TestStep{
			Config: workspaceConfig(`
  name         = "eu-west"
  external_ref = "cust-2"
  max_servers  = 2
  max_vcpus    = 16`),
			ConfigPlanChecks: expectUpdate(workspaceAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(workspaceAddr, "name", "eu-west"),
				resource.TestCheckResourceAttr(workspaceAddr, "external_ref", "cust-2"),
				resource.TestCheckResourceAttr(workspaceAddr, "max_vcpus", "16"),
				resource.TestCheckResourceAttr(workspaceAddr, "slug", "eu"),
			),
		},
		resource.TestStep{
			Config: workspaceConfig(`
  name        = "eu-west"
  max_servers = 2
  max_vcpus   = 16`),
			ConfigPlanChecks: expectUpdate(workspaceAddr),
			Check:            resource.TestCheckNoResourceAttr(workspaceAddr, "external_ref"),
		},
		resource.TestStep{
			ResourceName:      workspaceAddr,
			ImportState:       true,
			ImportStateVerify: true,
		},
	)
}

// The data source finds a Workspace by id and by external_ref, and the default Workspace by its id.
func TestPlanApplyWorkspaceDataSource(t *testing.T) {
	unitTest(t, testAPI{Workspace: newFakeWorkspaceService()},
		resource.TestStep{
			Config: `
resource "phron_workspace" "eu" {
  name         = "eu"
  external_ref = "cust-1"
}

data "phron_workspace" "by_ref" {
  external_ref = phron_workspace.eu.external_ref
}

data "phron_workspace" "by_id" {
  id = phron_workspace.eu.id
}

data "phron_workspace" "default" {
  id = "ws-default"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("data.phron_workspace.by_ref", "id", workspaceAddr, "id"),
				resource.TestCheckResourceAttrPair("data.phron_workspace.by_id", "external_ref", workspaceAddr, "external_ref"),
				resource.TestCheckResourceAttr("data.phron_workspace.default", "is_default", "true"),
				resource.TestCheckResourceAttr("data.phron_workspace.default", "name", "Default Workspace"),
			),
		},
	)
}

// A data source's external_ref that matches nothing, or more than one Workspace, is an error.
func TestPlanApplyWorkspaceDataSourceMatches(t *testing.T) {
	unitTest(t, testAPI{Workspace: newFakeWorkspaceService()},
		resource.TestStep{
			Config: `
resource "phron_workspace" "a" {
  name         = "a"
  external_ref = "shared"
}

resource "phron_workspace" "b" {
  name         = "b"
  external_ref = "shared"
}

data "phron_workspace" "many" {
  external_ref = "shared"
  depends_on   = [phron_workspace.a, phron_workspace.b]
}
`,
			ExpectError: regexp.MustCompile(`2 Workspaces have external_ref "shared"`),
		},
	)
	unitTest(t, testAPI{Workspace: newFakeWorkspaceService()},
		resource.TestStep{
			Config: `
data "phron_workspace" "none" {
  external_ref = "nobody"
}
`,
			ExpectError: regexp.MustCompile(`no Workspace has external_ref "nobody"`),
		},
	)
}

// A name the Organization already has (the default Workspace's, case-insensitively) is refused at create with the
// API's code and message, and nothing is saved in the state.
func TestPlanApplyWorkspaceNameTaken(t *testing.T) {
	unitTest(t, testAPI{Workspace: newFakeWorkspaceService()},
		resource.TestStep{
			Config:      workspaceConfig(`  name = "default workspace"`),
			ExpectError: regexp.MustCompile(`already_exists`),
		},
	)
}

// TestAccWorkspace creates a Workspace with a reference and limits, changes both, imports it and destroys it.
func TestAccWorkspace(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: workspaceConfig(`
  name         = "tf-acc-workspace"
  external_ref = "tf-acc-1"
  max_servers  = 1`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(workspaceAddr, "state", "active"),
					resource.TestCheckResourceAttr(workspaceAddr, "max_servers", "1"),
					resource.TestCheckResourceAttrSet(workspaceAddr, "id"),
				),
			},
			{
				Config: workspaceConfig(`
  name         = "tf-acc-workspace-renamed"
  external_ref = "tf-acc-2"
  max_servers  = 1
  max_vcpus    = 8`),
				ConfigPlanChecks: expectUpdate(workspaceAddr),
				Check:            resource.TestCheckResourceAttr(workspaceAddr, "max_vcpus", "8"),
			},
			{
				ResourceName:      workspaceAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}
