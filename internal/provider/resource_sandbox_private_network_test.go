package provider

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// wrapped matches a sentence of a diagnostic, which Terraform breaks into lines.
func wrapped(sentence string) *regexp.Regexp {
	return regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(sentence), " ", `\s+`))
}

func onNetworks(fake *fakeSandboxService, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := fake.networksOf("agent"); !slices.Equal(got, want) {
			return fmt.Errorf("the Sandbox is on %v, want %v", got, want)
		}
		return nil
	}
}

// A Sandbox takes its Private Networks at creation; a change is made in place on a running and on a paused Sandbox,
// with no pause or resume; `[]` detaches all; the argument left out leaves them; and the addresses are reported.
func TestPlanApplySandboxPrivateNetworks(t *testing.T) {
	fake := newFakeSandboxService()
	a := fake.addNetwork("a", "loc-1", "10.0.0.0/24", "")
	b := fake.addNetwork("b", "loc-1", "10.1.0.0/24", "")
	var firstID string
	sameSandbox := resource.TestCheckResourceAttrWith(sandboxAddr, "id", func(v string) error {
		if v != firstID {
			return fmt.Errorf("a change of the Private Networks made a new Sandbox: %s, was %s", v, firstID)
		}
		return nil
	})
	noPause := func(*terraform.State) error {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.pauses != 0 || fake.resumes != 0 {
			return fmt.Errorf("%d pauses and %d resumes, want none", fake.pauses, fake.resumes)
		}
		return nil
	}
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(fmt.Sprintf(`  private_network_ids = [%q]`, a)),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_ids.#", "1"),
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_gateway_addresses.%", "1"),
				resource.TestCheckTypeSetElemAttr(sandboxAddr, "private_network_gateway_addresses."+a+".*", a+"-gateway-1"),
				resource.TestCheckTypeSetElemAttr(sandboxAddr, "private_network_gateway_addresses."+a+".*", a+"-gateway-2"),
				onNetworks(fake, a),
				func(s *terraform.State) error {
					firstID = s.RootModule().Resources[sandboxAddr].Primary.ID
					return nil
				},
			),
		},
		resource.TestStep{ResourceName: sandboxAddr, ImportState: true, ImportStateVerify: true},
		resource.TestStep{
			Config:           sandboxConfig(fmt.Sprintf(`  private_network_ids = [%q, %q]`, a, b)),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_gateway_addresses.%", "2"),
				resource.TestCheckResourceAttr(sandboxAddr, "state", "running"),
				onNetworks(fake, a, b), sameSandbox, noPause,
			),
		},
		resource.TestStep{
			PreConfig:        func() { fake.pause(firstID) },
			Config:           sandboxConfig(fmt.Sprintf(`  private_network_ids = [%q]`, b)),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "state", "paused"),
				onNetworks(fake, b), sameSandbox, noPause,
			),
		},
		resource.TestStep{
			// The argument left out: what is attached stays.
			Config:           sandboxConfig(""),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			Check:            onNetworks(fake, b),
		},
		resource.TestStep{
			Config:           sandboxConfig(`  private_network_ids = []`),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_ids.#", "0"),
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_gateway_addresses.%", "0"),
				onNetworks(fake), sameSandbox,
			),
		},
		resource.TestStep{
			Config:      sandboxConfig(`  private_network_ids = ["1", "2", "3", "4", "5"]`),
			PlanOnly:    true,
			ExpectError: wrapped("at most 4"),
		},
		resource.TestStep{Config: sandboxConfig(`  private_network_ids = []`), PlanOnly: true},
	)
}

// Not set means what the template gives, read back; `[]` means none whatever the template names. The data source and an
// import report the template's list.
func TestPlanApplySandboxTemplatePrivateNetworks(t *testing.T) {
	fake := newFakeSandboxService()
	a := fake.addNetwork("a", "loc-1", "10.0.0.0/24", "")
	b := fake.addNetwork("b", "loc-1", "10.1.0.0/24", "")
	config := func(templateArgs, sandboxArgs string) string {
		return templateConfig(imageSourceConfig("ghcr.io/example/agent:1.4"), templateArgs) + fmt.Sprintf(`
resource "phron_sandbox" "agent" {
  name        = "agent"
  template_id = phron_sandbox_template.agent.id
  location    = "loc-1"
%s
}

data "phron_sandbox_template" "agent" {
  id = phron_sandbox_template.agent.id
}
`, sandboxArgs)
	}
	of := func(id string) string { return fmt.Sprintf("  private_network_ids = [%q]", id) }
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: config(of(a), ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(templateAddr, "private_network_ids.#", "1"),
				resource.TestCheckTypeSetElemAttr("data.phron_sandbox_template.agent", "private_network_ids.*", a),
				resource.TestCheckTypeSetElemAttr(sandboxAddr, "private_network_ids.*", a),
				onNetworks(fake, a),
			),
		},
		resource.TestStep{ResourceName: templateAddr, ImportState: true, ImportStateVerify: true},
		resource.TestStep{
			Config: config(of(b), ""),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(templateAddr, plancheck.ResourceActionDestroyBeforeCreate),
			}},
			Check: onNetworks(fake, b),
		},
		resource.TestStep{
			Config:           config(of(b), `  private_network_ids = []`),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check:            onNetworks(fake),
		},
		resource.TestStep{
			// Made anew with `[]`: the create asks for none, whatever the template names.
			Taint:  []string{sandboxAddr},
			Config: config(of(b), `  private_network_ids = []`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_ids.#", "0"),
				onNetworks(fake),
			),
		},
	)
}

// The API's refusals of an attachment are shown in its words, at create and at a change.
func TestPlanApplySandboxPrivateNetworksRefused(t *testing.T) {
	fake := newFakeSandboxService()
	fine := fake.addNetwork("a", "loc-1", "10.0.0.0/24", "")
	cases := map[string]struct {
		ids  []string
		says string
	}{
		"another Location": {[]string{fake.addNetwork("far", "loc-2", "10.2.0.0/24", "")}, "is in loc-2, and the Sandbox is in loc-1"},
		"not ready": {[]string{fake.addNetwork("new", "loc-1", "10.3.0.0/24",
			"Private Network new is not ready. It can be attached once it is.")}, "is not ready"},
		"a Shared File System's": {[]string{fake.addNetwork("fs", "loc-1", "10.4.0.0/24",
			"Private Network fs belongs to a Shared File System. Attach the Shared File System instead.")}, "belongs to a Shared File System"},
		"overlapping": {[]string{fine, fake.addNetwork("twin", "loc-1", "10.0.0.0/24", "")}, "overlap, so a Sandbox cannot be on both"},
	}
	for name, c := range cases {
		list := ""
		for _, id := range c.ids {
			list += fmt.Sprintf("%q,", id)
		}
		wanted := sandboxConfig("  private_network_ids = [" + list + "]")
		refused := wrapped(c.says)
		t.Run(name, func(t *testing.T) {
			unitTest(t, testAPI{Sandbox: fake},
				resource.TestStep{Config: wanted, ExpectError: refused},
			)
			unitTest(t, testAPI{Sandbox: fake},
				resource.TestStep{Config: sandboxConfig("")},
				resource.TestStep{Config: wanted, ExpectError: refused},
			)
		})
		if n := fake.live(); n != 0 {
			t.Fatalf("%s: %d Sandboxes are left", name, n)
		}
	}
}

// A network a Sandbox is on goes after the Sandbox at a destroy. A network the Sandbox still holds because the argument was taken out is refused in the API's words. That
// refused apply leaves no dependency of the Sandbox on the network in the state, so Terraform no longer orders the two:
// the Sandbox is detached first, with the network still declared, and the network is deleted in the next apply.
func TestPlanApplySandboxPrivateNetworkDeletedInOrder(t *testing.T) {
	fake := newFakeSandboxService()
	network := `resource "phron_private_network" "backend" {
  name     = "backend"
  location = "loc-1"
}
`
	attached := network + sandboxConfig(`  private_network_ids = [phron_private_network.backend.id]`)
	api := testAPI{Sandbox: fake, Server: &fakeSandboxNetworks{store: fake}}
	gone := func(*terraform.State) error {
		if n := fake.liveNetworks(); n != 0 {
			return fmt.Errorf("%d Private Networks are left", n)
		}
		return nil
	}
	unitTest(t, api,
		resource.TestStep{Config: attached},
		resource.TestStep{Config: attached, Destroy: true, Check: gone},
		resource.TestStep{Config: attached},
		resource.TestStep{
			Config:      sandboxConfig(""),
			ExpectError: wrapped("Detach every Sandbox from this Private Network"),
		},
		resource.TestStep{
			Config: network + sandboxConfig(`  private_network_ids = []`),
			Check:  onNetworks(fake),
		},
		resource.TestStep{Config: sandboxConfig(`  private_network_ids = []`), Check: gone},
	)

}

// One apply that both takes a network off a Sandbox and deletes it does not work by itself: Terraform deletes before it
// updates, the API refuses, and the Sandbox is not changed. With create_before_destroy on the network Terraform updates
// the Sandbox first, and the one apply works.
func TestPlanApplySandboxPrivateNetworkDetachedAndDeletedAtOnce(t *testing.T) {
	network := func(lifecycle string) string {
		return fmt.Sprintf("resource \"phron_private_network\" \"backend\" {\n  name     = \"backend\"\n  location = \"loc-1\"\n%s}\n", lifecycle)
	}
	on := sandboxConfig(`  private_network_ids = [phron_private_network.backend.id]`)
	off := sandboxConfig(`  private_network_ids = []`)

	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake, Server: &fakeSandboxNetworks{store: fake}},
		resource.TestStep{Config: network("") + on},
		resource.TestStep{Config: off, ExpectError: wrapped("Detach every Sandbox from this Private Network")},
		resource.TestStep{
			PreConfig: func() {
				if got := fake.networksOf("agent"); len(got) != 1 {
					t.Errorf("after the refused apply the Sandbox is on %v: the update ran", got)
				}
			},
			Config: network("") + off,
		},
	)

	fake = newFakeSandboxService()
	before := network("  lifecycle {\n    create_before_destroy = true\n  }\n")
	unitTest(t, testAPI{Sandbox: fake, Server: &fakeSandboxNetworks{store: fake}},
		resource.TestStep{Config: before + on},
		resource.TestStep{
			Config: off,
			Check: resource.ComposeAggregateTestCheckFunc(onNetworks(fake), func(*terraform.State) error {
				if n := fake.liveNetworks(); n != 0 {
					return fmt.Errorf("%d Private Networks are left", n)
				}
				return nil
			}),
		},
	)
}
