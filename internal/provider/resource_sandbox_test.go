package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const sandboxAddr = "phron_sandbox.agent"

// sandboxConfig is one phron_sandbox named "agent" from template tpl-1 in Location loc-1, with the extra arguments.
func sandboxConfig(args string) string {
	return fmt.Sprintf("resource \"phron_sandbox\" \"agent\" {\n  name        = \"agent\"\n  template_id = \"tpl-1\"\n  location    = \"loc-1\"\n%s\n}\n", args)
}

func expectReplace(addr string) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)}}
}

// A Sandbox is created and waited for until it is running, its timeouts change in place, a lifetime taken out of the
// configuration is removed, it is imported by id with no change to plan, and a new template version replaces it.
func TestPlanApplySandbox(t *testing.T) {
	fake := newFakeSandboxService()
	var firstID string
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(`  max_lifetime_seconds = 3600`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "state", "running"),
				resource.TestCheckResourceAttr(sandboxAddr, "state_reason", "none"),
				resource.TestCheckResourceAttr(sandboxAddr, "template_version", "1"),
				resource.TestCheckResourceAttr(sandboxAddr, "vcpus", "1"),
				resource.TestCheckResourceAttr(sandboxAddr, "memory_gib", "2"),
				resource.TestCheckResourceAttr(sandboxAddr, "disk_gib", "4"),
				resource.TestCheckResourceAttr(sandboxAddr, "workspace_id", "ws-default"),
				resource.TestCheckResourceAttr(sandboxAddr, "idle_timeout_seconds", "600"),
				resource.TestCheckResourceAttr(sandboxAddr, "paused_retention_seconds", "2592000"),
				resource.TestCheckResourceAttr(sandboxAddr, "max_lifetime_seconds", "3600"),
				func(s *terraform.State) error {
					firstID = s.RootModule().Resources[sandboxAddr].Primary.ID
					return nil
				},
			),
		},
		resource.TestStep{
			Config:           sandboxConfig(`  idle_timeout_seconds = 300`),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "idle_timeout_seconds", "300"),
				resource.TestCheckNoResourceAttr(sandboxAddr, "max_lifetime_seconds"),
				resource.TestCheckResourceAttrWith(sandboxAddr, "id", func(v string) error {
					if v != firstID {
						return fmt.Errorf("an in-place change made a new Sandbox: %s, was %s", v, firstID)
					}
					return nil
				}),
			),
		},
		resource.TestStep{
			ResourceName:      sandboxAddr,
			ImportState:       true,
			ImportStateVerify: true,
		},
		resource.TestStep{
			PreConfig: func() { fake.mu.Lock(); fake.newestVersion = 2; fake.mu.Unlock() },
			Config:    sandboxConfig(`  idle_timeout_seconds = 300`),
			// A newer version of the template changes nothing until the version is named.
			PlanOnly: true,
		},
		resource.TestStep{
			Config:           sandboxConfig("  idle_timeout_seconds = 300\n  template_version     = 2"),
			ConfigPlanChecks: expectReplace(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "template_version", "2"),
				resource.TestCheckResourceAttrWith(sandboxAddr, "id", func(v string) error {
					if v == firstID {
						return fmt.Errorf("a new template version kept the Sandbox %s", v)
					}
					return nil
				}),
			),
		},
	)
	if n := fake.live(); n != 0 {
		t.Fatalf("%d Sandboxes are left after the destroy", n)
	}
}

// A size is sent as given, a change of it replaces the Sandbox, and one without the other half of the size is refused
// before any call.
func TestPlanApplySandboxSize(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig("  vcpus      = 4\n  memory_gib = 8"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "vcpus", "4"),
				resource.TestCheckResourceAttr(sandboxAddr, "memory_gib", "8"),
			),
		},
		resource.TestStep{
			Config:           sandboxConfig("  vcpus      = 2\n  memory_gib = 8"),
			ConfigPlanChecks: expectReplace(sandboxAddr),
		},
		resource.TestStep{
			Config:           sandboxConfig("  vcpus      = 2\n  memory_gib = 8\n  disk_gib   = 40"),
			ConfigPlanChecks: expectReplace(sandboxAddr),
			Check:            resource.TestCheckResourceAttr(sandboxAddr, "disk_gib", "40"),
		},
		resource.TestStep{
			Config:           sandboxConfig("  vcpus      = 2\n  memory_gib = 8\n  disk_gib   = 2"),
			ConfigPlanChecks: expectReplace(sandboxAddr),
			Check:            resource.TestCheckResourceAttr(sandboxAddr, "disk_gib", "2"),
		},
		resource.TestStep{
			Config:      sandboxConfig("  vcpus      = 2\n  memory_gib = 8\n  disk_gib   = 1"),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`at least 2`),
		},
		resource.TestStep{
			Config:      sandboxConfig("  disk_gib = 40"),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`(?s)disk_gib.*vcpus|vcpus.*disk_gib`),
		},
		resource.TestStep{
			Config:      sandboxConfig("  vcpus = 2"),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`(?s)vcpus.*memory_gib`),
		},
		// The destroy after the steps runs with the last step's configuration, which must be one Terraform accepts.
		resource.TestStep{
			Config:   sandboxConfig("  vcpus      = 2\n  memory_gib = 8"),
			PlanOnly: true,
		},
	)
}

// The tier is standard when it is left out, is sent when it is named, and a change of it replaces the Sandbox.
func TestPlanApplySandboxTier(t *testing.T) {
	fake := newFakeSandboxService()
	tier := func(want string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr(sandboxAddr, "cpu", want)
	}
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{Config: sandboxConfig(""), Check: tier("standard")},
		resource.TestStep{Config: sandboxConfig(`  cpu = "standard"`), PlanOnly: true},
		resource.TestStep{
			Config:           sandboxConfig(`  cpu = "performance"`),
			ConfigPlanChecks: expectReplace(sandboxAddr),
			Check:            tier("performance"),
		},
		resource.TestStep{
			Config:      sandboxConfig(`  cpu = "fastest"`),
			ExpectError: regexp.MustCompile(`(?s)cpu.*performance`),
		},
		resource.TestStep{Config: sandboxConfig(""), PlanOnly: true},
	)
}

// A refusal of the create is shown as the API words it and leaves nothing in the state; a Sandbox that ends up
// quarantined is an error and stays in the state, tainted, so the next apply replaces it.
func TestPlanApplySandboxRefusedAndQuarantined(t *testing.T) {
	fake := newFakeSandboxService()
	fake.refuseLocation = "loc-1"
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config:      sandboxConfig(""),
			ExpectError: regexp.MustCompile(`resource_exhausted: the Workspace is at its limit of 8 running vCPUs`),
		},
	)
	if n := fake.live(); n != 0 {
		t.Fatalf("a refused create left %d Sandboxes", n)
	}

	held := newFakeSandboxService()
	held.quarantineOnCreate = true
	unitTest(t, testAPI{Sandbox: held},
		resource.TestStep{
			Config:      sandboxConfig(""),
			ExpectError: regexp.MustCompile(`the Sandbox is quarantined, not running`),
		},
	)
	if n := held.live(); n != 0 {
		t.Fatalf("the destroy after a failed create left %d Sandboxes", n)
	}
}

// A Sandbox that paused by itself is not a difference to apply, and one deleted outside Terraform is created again.
func TestPlanApplySandboxChangedOutsideTerraform(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{Config: sandboxConfig("")},
		resource.TestStep{
			PreConfig:        func() { fake.pause(fake.idOf("agent")) },
			Config:           sandboxConfig(""),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			Check:            resource.TestCheckResourceAttr(sandboxAddr, "state", "paused"),
		},
		resource.TestStep{
			PreConfig:        func() { fake.remove(fake.idOf("agent")) },
			Config:           sandboxConfig(""),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(sandboxAddr, plancheck.ResourceActionCreate)}},
			Check:            resource.TestCheckResourceAttr(sandboxAddr, "state", "running"),
		},
	)
}

// The egress policy and the stable name are set at create, the policy and the name's auth change in place, and a
// Sandbox whose configuration names neither shows none of them.
func TestPlanApplySandboxEgressAndStableName(t *testing.T) {
	fake := newFakeSandboxService()
	var firstID string
	sameID := resource.TestCheckResourceAttrWith(sandboxAddr, "id", func(v string) error {
		if v != firstID {
			return fmt.Errorf("an in-place change made a new Sandbox: %s, was %s", v, firstID)
		}
		return nil
	})
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(`  egress_default   = "deny"
  egress_rules     = [{ action = "allow", domain = "api.example.com", port_from = 443, port_to = 443 }]
  stable_name      = "agent-api"
  stable_name_auth = "bearer_token"`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "egress_default", "deny"),
				resource.TestCheckResourceAttr(sandboxAddr, "egress_rules.0.domain", "api.example.com"),
				resource.TestCheckResourceAttr(sandboxAddr, "stable_name_url", "https://agent-api.phronsandbox.com"),
				resource.TestCheckResourceAttr(sandboxAddr, "stable_name_token", "tok-agent-api"),
				func(s *terraform.State) error {
					firstID = s.RootModule().Resources[sandboxAddr].Primary.ID
					return nil
				},
			),
		},
		resource.TestStep{
			Config: sandboxConfig(`  egress_default   = "allow"
  stable_name      = "agent-api"
  stable_name_auth = "api_key"`),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "egress_default", "allow"),
				resource.TestCheckNoResourceAttr(sandboxAddr, "egress_rules.0.action"),
				resource.TestCheckNoResourceAttr(sandboxAddr, "stable_name_token"),
				sameID,
			),
		},
		resource.TestStep{
			Config:           sandboxConfig(""),
			ConfigPlanChecks: expectReplace(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(sandboxAddr, "egress_default"),
				resource.TestCheckNoResourceAttr(sandboxAddr, "stable_name"),
				resource.TestCheckNoResourceAttr(sandboxAddr, "stable_name_url"),
			),
		},
	)
}

// A Sandbox takes its File Systems at creation and a change of the list is applied in place: the running Sandbox is
// paused, changed and resumed, and a paused one stays paused. `[]` detaches all, and an `access` left out stays so.
func TestPlanApplySandboxFileSystems(t *testing.T) {
	fake := newFakeSandboxService()
	var firstID string
	sameSandbox := resource.TestCheckResourceAttrWith(sandboxAddr, "id", func(v string) error {
		if v != firstID {
			return fmt.Errorf("a change of the Shared File Systems made a new Sandbox: %s, was %s", v, firstID)
		}
		return nil
	})
	calls := func(pauses, resumes int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if fake.pauses != pauses || fake.resumes != resumes {
				return fmt.Errorf("%d pauses and %d resumes, want %d and %d", fake.pauses, fake.resumes, pauses, resumes)
			}
			return nil
		}
	}
	one := `  file_systems = [{ file_system_id = "fs-1", path = "/data" }]`
	two := `  file_systems = [{ file_system_id = "fs-1", path = "/data", access = "read_only" }, { file_system_id = "fs-2", path = "/ref" }]`
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(one),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "file_systems.#", "1"),
				resource.TestCheckNoResourceAttr(sandboxAddr, "file_systems.0.access"),
				func(s *terraform.State) error {
					firstID = s.RootModule().Resources[sandboxAddr].Primary.ID
					return nil
				},
			),
		},
		resource.TestStep{
			Config:           sandboxConfig(two),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "file_systems.#", "2"),
				resource.TestCheckResourceAttr(sandboxAddr, "state", "running"),
				sameSandbox, calls(1, 1),
			),
		},
		resource.TestStep{
			PreConfig:        func() { fake.pause(firstID) },
			Config:           sandboxConfig(`  file_systems = []`),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "file_systems.#", "0"),
				resource.TestCheckResourceAttr(sandboxAddr, "state", "paused"),
				sameSandbox, calls(1, 1),
			),
		},
		resource.TestStep{
			Config:      sandboxConfig(`  file_systems = [{ file_system_id = "fs-1", path = "data" }]`),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`absolute path`),
		},
		resource.TestStep{Config: sandboxConfig(`  file_systems = []`), PlanOnly: true},
	)
}
