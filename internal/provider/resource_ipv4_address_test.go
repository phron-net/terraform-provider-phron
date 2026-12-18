package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// These tests plan and apply configurations against the fake API (unitTest), as plan_apply_test.go does.

const ipv4Addr = "phron_ipv4_address.a"

// ipv4Config is one address in Location fsn, with extra attribute lines.
func ipv4Config(extra string) string {
	return fmt.Sprintf(`
resource "phron_ipv4_address" "a" {
  location = "fsn"
%s
}
`, extra)
}

// ipv4ServerConfig is the Server of serverConfig with an address attached through server_id, or none.
func ipv4ServerConfig(attach bool, extra string) string {
	server := serverConfig(serverSizeHCL)
	if !attach {
		return server + ipv4Config(extra)
	}
	return server + ipv4Config("  server_id = phron_server.web.id\n"+extra)
}

// An address is bought held, attached in place to a Server, given a reverse DNS name, moved off the Server and
// destroyed with the test. Each step's plan is empty after the apply (unitTest).
func TestPlanApplyIPv4Address(t *testing.T) {
	fake := newFakeServerService()
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			Config: ipv4ServerConfig(false, ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ipv4Addr, "address", "203.0.113.1"),
				resource.TestCheckResourceAttr(ipv4Addr, "is_main", "false"),
				resource.TestCheckResourceAttr(ipv4Addr, "state", "held"),
				resource.TestCheckResourceAttr(ipv4Addr, "reverse_dns", ""),
				resource.TestCheckNoResourceAttr(ipv4Addr, "server_id"),
				resource.TestCheckResourceAttr("phron_server.web", "ipv4_addresses.#", "0"),
			),
		},
		resource.TestStep{
			Config:           ipv4ServerConfig(true, ""),
			ConfigPlanChecks: expectUpdate(ipv4Addr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair(ipv4Addr, "server_id", "phron_server.web", "id"),
				resource.TestCheckResourceAttr(ipv4Addr, "is_main", "true"),
			),
		},
		resource.TestStep{
			Config:           ipv4ServerConfig(true, `  reverse_dns = "mail.example.com"`),
			ConfigPlanChecks: expectUpdate(ipv4Addr),
			// The Server is read again before this plan, so its list shows the attach made in the step before.
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ipv4Addr, "reverse_dns", "mail.example.com"),
				resource.TestCheckResourceAttr("phron_server.web", "ipv4_addresses.#", "1"),
				resource.TestCheckResourceAttr("phron_server.web", "ipv4_addresses.0", "203.0.113.1"),
			),
		},
		resource.TestStep{
			Config:           ipv4ServerConfig(false, `  reverse_dns = "mail.example.com"`),
			ConfigPlanChecks: expectUpdate(ipv4Addr),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(ipv4Addr, "server_id"),
				resource.TestCheckResourceAttr(ipv4Addr, "is_main", "false"),
			),
		},
		// The same configuration again: the refresh before this plan reads the Server without the address.
		resource.TestStep{
			Config: ipv4ServerConfig(false, `  reverse_dns = "mail.example.com"`),
			Check:  resource.TestCheckResourceAttr("phron_server.web", "ipv4_addresses.#", "0"),
		},
	)
}

// An address bought and attached in one create with a reverse DNS name keeps that name. The API answers the attach
// with no name, and the name only once it is set, so the state must not keep the intermediate answer.
func TestPlanApplyIPv4AddressNamedAtCreate(t *testing.T) {
	unitTest(t, testAPI{Server: newFakeServerService()},
		resource.TestStep{
			Config: ipv4ServerConfig(true, `  reverse_dns = "mail.example.com"`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ipv4Addr, "reverse_dns", "mail.example.com"),
				resource.TestCheckResourceAttr(ipv4Addr, "is_main", "true"),
			),
		},
	)
}

// A Server created with new_ipv4_addresses holds them, main first, and the count cannot change afterwards.
func TestPlanApplyServerNewIPv4Addresses(t *testing.T) {
	fake := newFakeServerService()
	const web = "phron_server.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			Config: serverConfig(serverSizeHCL + "  new_ipv4_addresses = 2"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "new_ipv4_addresses", "2"),
				resource.TestCheckResourceAttr(web, "ipv4_addresses.#", "2"),
				resource.TestCheckResourceAttr(web, "ipv4_addresses.0", "203.0.113.1"),
				resource.TestCheckResourceAttr(web, "ipv4_addresses.1", "203.0.113.2"),
			),
		},
		resource.TestStep{
			Config:      serverConfig(serverSizeHCL + "  new_ipv4_addresses = 3"),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`New IPv4 Addresses are set at creation only`),
		},
	)
}

// A Server is created with the held addresses it names (ipv4_address_ids), and naming others on it later is refused when the
// plan is made, as new_ipv4_addresses is (ticket 25).
func TestPlanApplyServerHeldIPv4AddressIDs(t *testing.T) {
	const web = "phron_server.web"
	const first = "0198a1b2-0000-7000-8000-000000000001"
	unitTest(t, testAPI{Server: newFakeServerService()},
		resource.TestStep{
			Config: serverConfig(serverSizeHCL + "  ipv4_address_ids = [\"" + first + "\"]"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "ipv4_address_ids.#", "1"),
				resource.TestCheckResourceAttr(web, "ipv4_address_ids.0", first),
			),
		},
		resource.TestStep{
			Config:      serverConfig(serverSizeHCL + "  ipv4_address_ids = [\"0198a1b2-0000-7000-8000-000000000002\"]"),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`IPv4 Address ids are set at creation only`),
		},
	)
}

// A Server with no addresses has an empty ipv4_addresses, and new_ipv4_addresses takes 0 to 8.
func TestPlanApplyServerNewIPv4AddressesRange(t *testing.T) {
	unitTest(t, testAPI{Server: newFakeServerService()},
		resource.TestStep{
			Config:      serverConfig(serverSizeHCL + "  new_ipv4_addresses = 9"),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`value must be between 0 and 8`),
		},
	)
}
