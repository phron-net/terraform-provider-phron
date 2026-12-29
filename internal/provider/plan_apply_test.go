package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// These tests plan and apply configurations with Terraform against the fake API (unitTest). Terraform itself checks
// that each apply's result matches its plan and that the plan after each step is empty: the checks that found
// "inconsistent result after apply" in live applies.

// serverConfig is one Server on the Private Network pn-1, with extra attribute lines.
func serverConfig(extra string) string {
	return fmt.Sprintf(`
resource "phron_server" "web" {
  name                = "web"
  operating_system_id = "debian-13"
  ssh_key_ids         = ["key-1"]
  location            = "fsn"
  private_network_ids = ["pn-1"]
%s
}
`, extra)
}

const serverSizeHCL = `
  vcpus      = 2
  memory_gib = 4
  disk_gib   = 40
`

func expectUpdate(addr string) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}
}

// A Server is created, and every attribute that changes in place does so without a replacement and leaves nothing
// unknown: the allowed addresses alone (once left state and power unknown), a boot URL with them, a resize, the own
// /64 (a new address) and the scheduled disk backups.
func TestPlanApplyServer(t *testing.T) {
	fake := newFakeServerService()
	const web = "phron_server.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			Config: serverConfig(serverSizeHCL),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "state", "running"),
				resource.TestCheckResourceAttr(web, "ipv6_prefix", "2001:db8:1::/64"),
				resource.TestCheckResourceAttr(web, "workspace_id", "ws-default"),
			),
		},
		resource.TestStep{
			Config:           serverConfig(serverSizeHCL + `  private_network_allowed_addresses = { "pn-1" = ["10.0.0.50"] }`),
			ConfigPlanChecks: expectUpdate(web),
			Check:            resource.TestCheckResourceAttr(web, "private_network_allowed_addresses.pn-1.0", "10.0.0.50"),
		},
		resource.TestStep{
			Config: serverConfig(serverSizeHCL + `
  private_network_allowed_addresses = { "pn-1" = ["10.0.0.51"] }
  private_network_boot_urls         = { "pn-1" = "http://10.0.0.2/boot.ipxe" }`),
			ConfigPlanChecks: expectUpdate(web),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "private_network_allowed_addresses.pn-1.0", "10.0.0.51"),
				resource.TestCheckResourceAttr(web, "private_network_boot_urls.pn-1", "http://10.0.0.2/boot.ipxe"),
			),
		},
		resource.TestStep{
			Config: serverConfig(`
  vcpus      = 4
  memory_gib = 8
  disk_gib   = 80`),
			ConfigPlanChecks: expectUpdate(web),
			Check:            resource.TestCheckResourceAttr(web, "vcpus", "4"),
		},
		resource.TestStep{
			Config: serverConfig(`
  vcpus      = 4
  memory_gib = 8
  disk_gib   = 80
  own_prefix = true`),
			ConfigPlanChecks: expectUpdate(web),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "ipv6_prefix", "2001:db8:2::/64"),
				resource.TestCheckResourceAttr(web, "ssh_address", "2001:db8:2::10"),
			),
		},
		resource.TestStep{
			Config: serverConfig(`
  vcpus                  = 4
  memory_gib             = 8
  disk_gib               = 80
  own_prefix             = true
  scheduled_disk_backups = true`),
			ConfigPlanChecks: expectUpdate(web),
			Check:            resource.TestCheckResourceAttr(web, "scheduled_disk_backups", "true"),
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.servers) != 0 {
		t.Fatalf("the Server outlived the destroy: %v", fake.servers)
	}
}

// fresh_own_prefix is set with the create or with the update that buys the own /64, and the API never reports it: the
// state keeps the configured value and the plan after each step is empty, and changing it alone is an update that calls
// nothing in the API.
func TestPlanApplyServerFreshOwnPrefix(t *testing.T) {
	fake := newFakeServerService()
	const web = "phron_server.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			Config: serverConfig(serverSizeHCL + `
  own_prefix       = true
  fresh_own_prefix = true`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(web, "own_prefix", "true"),
				resource.TestCheckResourceAttr(web, "fresh_own_prefix", "true"),
				resource.TestCheckResourceAttr(web, "ipv6_prefix", "2001:db8:2::/64"),
			),
		},
		resource.TestStep{
			Config:           serverConfig(serverSizeHCL + `  own_prefix = true`),
			ConfigPlanChecks: expectUpdate(web),
			Check:            resource.TestCheckResourceAttr(web, "fresh_own_prefix", "false"),
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.lastCreate.GetFreshOwnPrefix() || len(fake.resizes) != 0 {
		t.Fatalf("create fresh_own_prefix %v, resizes %d", fake.lastCreate.GetFreshOwnPrefix(), len(fake.resizes))
	}
}

// With no 10 Gbit room the Server is created on 1gbps and the apply warns; the state keeps "10gbps", so the refresh after
// the apply shows the change again (the next apply retries it).
func TestPlanApplyServerTenGbpsWithoutRoom(t *testing.T) {
	fake := newFakeServerService()
	fake.uplinkNoRoom = true
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			Config:             serverConfig(serverSizeHCL + `  uplink = "10gbps"`),
			ExpectNonEmptyPlan: true,
			Check:              resource.TestCheckResourceAttr("phron_server.web", "uplink", "10gbps"),
		},
	)
}

// The BMC is turned on with the Server's password, a changed rotate_triggers issues a new one in place, and
// destroying the BMC turns it off.
func TestPlanApplyServerBmc(t *testing.T) {
	fake := newFakeServerService()
	cfg := func(trigger string) string {
		return serverConfig(serverSizeHCL) + fmt.Sprintf(`
resource "phron_server_bmc" "web" {
  server_id       = phron_server.web.id
  rotate_triggers = { v = %q }
}
`, trigger)
	}
	const bmc = "phron_server_bmc.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{
			Config: cfg("1"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(bmc, "password", "pw-1"),
				resource.TestCheckResourceAttr(bmc, "username", "admin"),
			),
		},
		resource.TestStep{
			Config:           cfg("2"),
			ConfigPlanChecks: expectUpdate(bmc),
			Check:            resource.TestCheckResourceAttr(bmc, "password", "pw-2"),
		},
	)
}

func loadBalancerConfig(name, extraListener string) string {
	return fmt.Sprintf(`
resource "phron_load_balancer" "lb" {
  name     = %q
  location = "fsn1"
  type     = "lb11"

  listener {
    port        = 443
    target_port = 8443
  }
%s}

data "phron_load_balancer" "lb" {
  id = phron_load_balancer.lb.id
}
`, name, extraListener)
}

// A listener without a health check reads back unset although the API echoes a TCP check on it (the data source shows
// it as "tcp"); a rename and an added listener with an HTTP check update in place.
func TestPlanApplyLoadBalancer(t *testing.T) {
	fake := newFakeLoadBalancerService()
	const lb = "phron_load_balancer.lb"
	unitTest(t, testAPI{LoadBalancer: fake},
		resource.TestStep{
			Config: loadBalancerConfig("edge", ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(lb, "state", "active"),
				resource.TestCheckResourceAttr(lb, "algorithm", "round_robin"),
				resource.TestCheckNoResourceAttr(lb, "listener.0.health_check.protocol"),
				resource.TestCheckResourceAttr("data.phron_load_balancer.lb", "listeners.0.health_check.protocol", "tcp"),
			),
		},
		resource.TestStep{
			Config: loadBalancerConfig("edge-2", `
  listener {
    port        = 80
    target_port = 8080
    health_check = {
      protocol  = "http"
      http_path = "/healthz"
    }
  }
`),
			ConfigPlanChecks: expectUpdate(lb),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(lb, "name", "edge-2"),
				resource.TestCheckResourceAttr(lb, "listener.#", "2"),
				resource.TestMatchResourceAttr(lb, "created_at", regexp.MustCompile(`^\d{4}-`)),
			),
		},
	)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.lbs) != 0 {
		t.Fatalf("the load balancer outlived the destroy: %v", fake.lbs)
	}
}

// A resize the API refuses leaves the state on what the Server holds (a fresh read), so the next apply sends it again
// and succeeds once the room is there.
func TestPlanApplyServerFailedResize(t *testing.T) {
	fake := newFakeServerService()
	const web = "phron_server.web"
	unitTest(t, testAPI{Server: fake},
		resource.TestStep{Config: serverConfig(serverSizeHCL)},
		resource.TestStep{
			PreConfig:   func() { fake.mu.Lock(); fake.resizeExhausted = true; fake.mu.Unlock() },
			Config:      serverConfig(serverSizeHCL + `  uplink = "10gbps"`),
			ExpectError: regexp.MustCompile(`resource_exhausted`),
		},
		resource.TestStep{
			PreConfig:        func() { fake.mu.Lock(); fake.resizeExhausted = false; fake.mu.Unlock() },
			Config:           serverConfig(serverSizeHCL + `  uplink = "10gbps"`),
			ConfigPlanChecks: expectUpdate(web),
			Check:            resource.TestCheckResourceAttr(web, "uplink", "10gbps"),
		},
	)
}

func fileSystemConfig(cache int) string {
	return fmt.Sprintf(`
data "phron_file_system_quote" "fs" {
  location       = "hel1"
  cache_size_gib = %[1]d
}

resource "phron_file_system" "fs" {
  name                  = "media"
  location              = "hel1"
  bucket                = "uploads"
  cache_size_gib        = %[1]d
  accepted_hourly_price = data.phron_file_system_quote.fs.hourly_price
  accepted_currency     = data.phron_file_system_quote.fs.currency
}
`, cache)
}

// A File System is created at the quoted price and resized in place. A resize the platform does not carry out fails and
// leaves the state on the cache the File System has, so the next apply resizes again.
func TestPlanApplyFileSystem(t *testing.T) {
	fake := newFakeFileSystemService()
	const fs = "phron_file_system.fs"
	unitTest(t, testAPI{Server: &fakeNetworkServer{}, FileSystem: fake},
		resource.TestStep{
			Config: fileSystemConfig(50),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(fs, "state", "active"),
				resource.TestCheckResourceAttr(fs, "hourly_price", "0.0421"),
			),
		},
		resource.TestStep{
			PreConfig:   func() { fake.mu.Lock(); fake.refuseResize = true; fake.mu.Unlock() },
			Config:      fileSystemConfig(100),
			ExpectError: regexp.MustCompile(`kept its 50 GiB cache`),
		},
		resource.TestStep{
			PreConfig:        func() { fake.mu.Lock(); fake.refuseResize = false; fake.mu.Unlock() },
			Config:           fileSystemConfig(100),
			ConfigPlanChecks: expectUpdate(fs),
			Check:            resource.TestCheckResourceAttr(fs, "cache_size_gib", "100"),
		},
	)
	if fake.count() != 0 {
		t.Fatalf("the Shared File System outlived the destroy")
	}
}
