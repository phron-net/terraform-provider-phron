# An existing load balancer, read by its id.
data "phron_load_balancer" "web" {
  id = "<load balancer id>"
}

output "web_address" {
  value = data.phron_load_balancer.web.ipv6_address
}
