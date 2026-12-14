package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// testAccLoadBalancerConfig is one lb11 in fsn1 with a listener for each port given, 443 to 8443 for the first. It has
// no targets, so it needs no Server.
func testAccLoadBalancerConfig(name string, extraListener bool) string {
	extra := ""
	if extraListener {
		extra = `
  listener {
    port        = 80
    target_port = 8080
    health_check = {
      protocol  = "http"
      http_path = "/healthz"
    }
  }
`
	}
	return fmt.Sprintf(`
provider "phron" {}

resource "phron_load_balancer" "test" {
  name     = %q
  location = "fsn1"
  type     = "lb11"

  listener {
    port        = 443
    target_port = 8443
  }
%s}

data "phron_load_balancer" "test" {
  id = phron_load_balancer.test.id
}
`, name, extra)
}

// TestAccLoadBalancer creates a load balancer, renames it, adds a listener, imports it and destroys it. The test
// framework destroys the load balancer when the steps end, also when a step fails.
func TestAccLoadBalancer(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccLoadBalancerConfig("tf-acc-lb", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phron_load_balancer.test", "state", "active"),
					resource.TestCheckResourceAttr("phron_load_balancer.test", "type", "lb11"),
					resource.TestCheckResourceAttr("phron_load_balancer.test", "algorithm", "round_robin"),
					resource.TestCheckResourceAttr("phron_load_balancer.test", "listener.#", "1"),
					resource.TestCheckResourceAttr("phron_load_balancer.test", "target_server_ids.#", "0"),
					resource.TestCheckResourceAttrSet("phron_load_balancer.test", "ipv6_address"),
					resource.TestCheckResourceAttrSet("phron_load_balancer.test", "created_at"),
					resource.TestCheckResourceAttrPair("data.phron_load_balancer.test", "ipv6_address", "phron_load_balancer.test", "ipv6_address"),
					resource.TestCheckResourceAttr("data.phron_load_balancer.test", "listeners.#", "1"),
				),
			},
			{
				Config: testAccLoadBalancerConfig("tf-acc-lb-renamed", false),
				Check:  resource.TestCheckResourceAttr("phron_load_balancer.test", "name", "tf-acc-lb-renamed"),
			},
			{
				Config: testAccLoadBalancerConfig("tf-acc-lb-renamed", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phron_load_balancer.test", "listener.#", "2"),
					resource.TestCheckResourceAttr("phron_load_balancer.test", "state", "active"),
				),
			},
			{
				ResourceName:      "phron_load_balancer.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}
