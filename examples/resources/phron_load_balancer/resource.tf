# A load balancer with one public IPv6 address of its own. It spreads connections over Servers of the same Workspace and
# Location. Creating it waits until it is active.
resource "phron_load_balancer" "web" {
  name      = "web"
  location  = "fsn1"        # the Location of the target Servers
  type      = "lb11"        # lb11, lb21 or lb31; changes in place
  algorithm = "round_robin" # or least_connections, source_hash

  # Port 443 on the load balancer's address goes to port 8443 on the targets.
  listener {
    port        = 443
    target_port = 8443
    # proxy_protocol = "v2" # send the client's address to the target with the PROXY protocol
  }

  # Port 80 goes to port 8080; a target is healthy while GET /healthz answers 2xx or 3xx. Without health_check
  # the load balancer checks a TCP connect to the target port.
  listener {
    port        = 80
    target_port = 8080
    health_check = {
      protocol  = "http"
      http_path = "/healthz"
    }
  }

  target_server_ids = [phron_server.web.id]
}

output "web_address" {
  value = phron_load_balancer.web.ipv6_address
}
