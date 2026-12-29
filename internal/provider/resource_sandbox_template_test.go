package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const templateAddr = "phron_sandbox_template.agent"

// templateConfig is one phron_sandbox_template named "agent-base" of 2 vCPUs and 4 GiB, with the source and the extra
// arguments.
func templateConfig(source, args string) string {
	return fmt.Sprintf("resource \"phron_sandbox_template\" \"agent\" {\n  name       = \"agent-base\"\n  vcpus      = 2\n  memory_gib = 4\n%s\n%s\n}\n", source, args)
}

func imageSourceConfig(ref string) string {
	return fmt.Sprintf("  image = %q", ref)
}

// A template is created from an image and waited for until its version is published; a new image publishes a version
// in place, so the id stays and published_version moves; import reads the image back; a size change replaces it; and
// destroy deletes it.
func TestPlanApplySandboxTemplate(t *testing.T) {
	fake := newFakeSandboxService()
	var firstID string
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: templateConfig(imageSourceConfig("ghcr.io/example/agent:1.4"), ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(templateAddr, "published_version", "1"),
				resource.TestCheckResourceAttr(templateAddr, "class", "code"),
				resource.TestCheckResourceAttr(templateAddr, "idle_timeout_seconds", "600"),
				resource.TestCheckResourceAttr(templateAddr, "egress_default", "allow"),
				resource.TestCheckResourceAttr(templateAddr, "workspace_id", "ws-default"),
				resource.TestCheckResourceAttr(templateAddr, "vcpus", "2"),
				resource.TestCheckResourceAttr(templateAddr, "memory_gib", "4"),
				resource.TestCheckResourceAttr(templateAddr, "disk_gib", "4"),
				func(s *terraform.State) error {
					firstID = s.RootModule().Resources[templateAddr].Primary.ID
					return nil
				},
			),
		},
		resource.TestStep{
			Config:           templateConfig(imageSourceConfig("ghcr.io/example/agent:1.5"), ""),
			ConfigPlanChecks: expectUpdate(templateAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(templateAddr, "published_version", "2"),
				resource.TestCheckResourceAttrWith(templateAddr, "id", func(v string) error {
					if v != firstID {
						return fmt.Errorf("a new image made a new template: %s, was %s", v, firstID)
					}
					return nil
				}),
			),
		},
		resource.TestStep{
			ResourceName:      templateAddr,
			ImportState:       true,
			ImportStateVerify: true,
		},
		resource.TestStep{
			Config:           strings.Replace(templateConfig(imageSourceConfig("ghcr.io/example/agent:1.5"), ""), "vcpus      = 2", "vcpus      = 8", 1),
			ConfigPlanChecks: expectReplace(templateAddr),
			Check:            resource.TestCheckResourceAttr(templateAddr, "vcpus", "8"),
		},
		resource.TestStep{
			Config:           strings.Replace(templateConfig(imageSourceConfig("ghcr.io/example/agent:1.5"), "  disk_gib = 30"), "vcpus      = 2", "vcpus      = 8", 1),
			ConfigPlanChecks: expectReplace(templateAddr),
			Check:            resource.TestCheckResourceAttr(templateAddr, "disk_gib", "30"),
		},
		resource.TestStep{
			Config:           strings.Replace(templateConfig(imageSourceConfig("ghcr.io/example/agent:1.5"), "  disk_gib = 2"), "vcpus      = 2", "vcpus      = 8", 1),
			ConfigPlanChecks: expectReplace(templateAddr),
			Check:            resource.TestCheckResourceAttr(templateAddr, "disk_gib", "2"),
		},
	)
	if n := fake.liveTemplates(); n != 0 {
		t.Fatalf("%d templates are left after the destroy", n)
	}
}

// A template that denies by default sends that action and reads it back.
func TestPlanApplySandboxTemplateDenyingEgress(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: templateConfig(imageSourceConfig("ghcr.io/example/agent:1.4"), `  egress_default = "deny"`),
			Check:  resource.TestCheckResourceAttr(templateAddr, "egress_default", "deny"),
		},
		resource.TestStep{ResourceName: templateAddr, ImportState: true, ImportStateVerify: true},
	)
}

// A Dockerfile is built, and a new Dockerfile publishes a version in place.
func TestPlanApplySandboxTemplateFromDockerfile(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: templateConfig("  dockerfile = \"FROM debian:13\"", ""),
			Check:  resource.TestCheckResourceAttr(templateAddr, "published_version", "1"),
		},
		resource.TestStep{
			Config:           templateConfig("  dockerfile = \"FROM debian:13\\nRUN true\"", ""),
			ConfigPlanChecks: expectUpdate(templateAddr),
			Check:            resource.TestCheckResourceAttr(templateAddr, "published_version", "2"),
		},
	)
	if n := fake.liveTemplates(); n != 0 {
		t.Fatalf("%d templates are left after the destroy", n)
	}
}

// A version that ends FAILED is an error with the API's reason; the template stays in the state, so the destroy after
// the failed apply deletes it.
func TestPlanApplySandboxTemplateFailedVersion(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config:      templateConfig(imageSourceConfig("ghcr.io/example/broken:1"), ""),
			ExpectError: regexp.MustCompile(`version 1 of the template failed: the image cannot be pulled`),
		},
	)
	if n := fake.liveTemplates(); n != 0 {
		t.Fatalf("%d templates are left after the failed create was destroyed", n)
	}
}

// A repository is a source of its own: a new ref publishes a version in place, which carries replace_oldest_unused,
// a change to that alone publishes nothing, and an import reads the repository back.
func TestPlanApplySandboxTemplateFromRepository(t *testing.T) {
	fake := newFakeSandboxService()
	config := func(ref, replace string) string {
		source := fmt.Sprintf("  class = \"computer\"\n  repository = { url = \"https://git.example/a\", ref = %q, secret = \"GITHUB\" }", ref)
		return templateConfig(source, replace)
	}
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: config("v1", ""),
			Check:  resource.TestCheckResourceAttr(templateAddr, "published_version", "1"),
		},
		resource.TestStep{
			Config:           config("v2", "  replace_oldest_unused = true"),
			ConfigPlanChecks: expectUpdate(templateAddr),
			Check:            resource.TestCheckResourceAttr(templateAddr, "published_version", "2"),
		},
		resource.TestStep{
			Config:           config("v2", ""),
			ConfigPlanChecks: expectUpdate(templateAddr),
			Check:            resource.TestCheckResourceAttr(templateAddr, "published_version", "2"),
		},
		resource.TestStep{
			ResourceName:      templateAddr,
			ImportState:       true,
			ImportStateVerify: true,
		},
	)
	if len(fake.replacedOldest) != 1 || !fake.replacedOldest[0] {
		t.Fatalf("replace_oldest_unused of the publishes was %v", fake.replacedOldest)
	}
}

// The source and the registry credentials are checked before any call.
func TestPlanApplySandboxTemplateValidation(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config:      templateConfig("  image = \"img:1\"\n  dockerfile = \"FROM debian:13\"", ""),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`Exactly one of these attributes must be configured`),
		},
		resource.TestStep{
			Config:      templateConfig("  dockerfile = \"FROM debian:13\"", "  registry_username = \"robot\""),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`registry_username.*dockerfile|dockerfile.*registry_username`),
		},
		resource.TestStep{
			Config:      templateConfig(imageSourceConfig("img:1"), "  registry_username = \"robot\""),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`must be configured together`),
		},
	)
	if n := fake.liveTemplates() + fake.live(); n != 0 {
		t.Fatalf("a refused configuration reached the API: %d objects", n)
	}
}

// The agent deployment: a Sandbox names the template's published_version. Publishing a new image moves the template to
// version 2 in place, and the Sandbox that runs version 1 is replaced to run version 2. Destroy removes both.
func TestPlanApplySandboxTemplateAndSandbox(t *testing.T) {
	fake := newFakeSandboxService()
	const sandboxConfigAddr = "phron_sandbox.agent"
	config := func(ref string) string {
		return fmt.Sprintf(`resource "phron_sandbox_template" "agent" {
  name       = "agent-base"
  vcpus      = 2
  memory_gib = 4
  image      = %q
}

resource "phron_sandbox" "agent" {
  name             = "agent"
  template_id      = phron_sandbox_template.agent.id
  template_version = phron_sandbox_template.agent.published_version
  location         = "loc-1"
}
`, ref)
	}
	var firstSandboxID string
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: config("ghcr.io/example/agent:1.4"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxConfigAddr, "template_version", "1"),
				resource.TestCheckResourceAttr(sandboxConfigAddr, "state", "running"),
				func(s *terraform.State) error {
					firstSandboxID = s.RootModule().Resources[sandboxConfigAddr].Primary.ID
					return nil
				},
			),
		},
		resource.TestStep{
			Config: config("ghcr.io/example/agent:1.5"),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(templateAddr, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(sandboxConfigAddr, plancheck.ResourceActionDestroyBeforeCreate),
			}},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(templateAddr, "published_version", "2"),
				resource.TestCheckResourceAttr(sandboxConfigAddr, "template_version", "2"),
				resource.TestCheckResourceAttrWith(sandboxConfigAddr, "id", func(v string) error {
					if v == firstSandboxID {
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
	if n := fake.liveTemplates(); n != 0 {
		t.Fatalf("%d templates are left after the destroy", n)
	}
}

// A template takes File Systems for its Sandboxes; another list replaces it, the same list written differently does
// not, and an import reads the list back.
func TestPlanApplySandboxTemplateFileSystems(t *testing.T) {
	fake := newFakeSandboxService()
	config := func(entry string) string {
		return templateConfig(imageSourceConfig("ghcr.io/example/agent:1.4"), "  file_systems = [{ "+entry+" }]")
	}
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: config(`file_system_id = "fs-1", path = "/data"`),
			Check:  resource.TestCheckResourceAttr(templateAddr, "file_systems.#", "1"),
		},
		resource.TestStep{
			Config:           config(`file_system_id = "fs-1", path = "/data", access = "read_write"`),
			ConfigPlanChecks: expectUpdate(templateAddr),
		},
		resource.TestStep{
			ResourceName:      templateAddr,
			ImportState:       true,
			ImportStateVerify: true,
		},
		resource.TestStep{
			Config:           config(`file_system_id = "fs-1", path = "/data", access = "read_only"`),
			ConfigPlanChecks: expectReplace(templateAddr),
		},
	)
}
