package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Ports are set once the Sandbox runs, replaced as a whole per network, and close with `{}`; the address and the wake
// switch are reported and changed in place.
func TestPlanApplySandboxPrivateNetworkPorts(t *testing.T) {
	fake := newFakeSandboxService()
	a := fake.addNetwork("a", "loc-1", "10.0.0.0/24", "")
	on := `  private_network_ids = ["` + a + `"]
`
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(on + `  private_network_ports = { "` + a + `" = [5432, 8000] }
  wake_on_private_network_connection = false`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_ports."+a+".#", "2"),
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_addresses."+a, "10.0.0.9"),
				resource.TestCheckResourceAttr(sandboxAddr, "wake_on_private_network_connection", "false"),
			),
		},
		resource.TestStep{
			Config: sandboxConfig(on + `  private_network_ports = {}
  wake_on_private_network_connection = true`),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(sandboxAddr, "private_network_addresses.%", "0"),
				resource.TestCheckResourceAttr(sandboxAddr, "wake_on_private_network_connection", "true"),
			),
		},
	)
}

// A port the API never accepts is refused before anything is made.
func TestPlanApplySandboxPrivateNetworkPortRefused(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config:      sandboxConfig(`  private_network_ports = { "pn" = [25] }`),
			ExpectError: wrapped("value must be none of"),
		},
	)
}

// The switch goes in the create, is on when it is left out, and changes in place.
func TestPlanApplySandboxWakeOnRequest(t *testing.T) {
	fake := newFakeSandboxService()
	unitTest(t, testAPI{Sandbox: fake},
		resource.TestStep{
			Config: sandboxConfig(`  wake_on_request = false`),
			Check:  resource.TestCheckResourceAttr(sandboxAddr, "wake_on_request", "false"),
		},
		resource.TestStep{
			Config:           sandboxConfig(`  wake_on_request = true`),
			ConfigPlanChecks: expectUpdate(sandboxAddr),
			Check:            resource.TestCheckResourceAttr(sandboxAddr, "wake_on_request", "true"),
		},
	)
	unitTest(t, testAPI{Sandbox: newFakeSandboxService()},
		resource.TestStep{
			Config: sandboxConfig(""),
			Check:  resource.TestCheckResourceAttr(sandboxAddr, "wake_on_request", "true"),
		},
	)
}
