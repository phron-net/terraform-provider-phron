# A private network between Servers of one Workspace in one Location. There is no charge for it.
resource "phron_private_network" "backend" {
  name     = "backend"
  location = "fsn1" # an id from data.phron_locations

  # ipv4_cidr = "10.0.0.0/24" # optional: private (RFC 1918), /16 to /28; empty picks the first free 10.N.0.0/24
  ipv6 = true # also draw a unique local IPv6 /64 (see ipv6_cidr)
}

# Attach Servers when they are created. Each gets a second network interface
# on the network, configured at first boot.
resource "phron_server" "db" {
  name                = "db-1"
  location            = phron_private_network.backend.location
  operating_system_id = data.phron_operating_systems.all.operating_systems[0].id
  ssh_key_ids         = [phron_ssh_key.admin.id]
  private_network_ids = [phron_private_network.backend.id]

  # An address that moves between this Server and db-2 (see below): the network lets it through.
  private_network_allowed_addresses = {
    (phron_private_network.backend.id) = ["10.0.0.50"]
  }

  vcpus      = 2
  memory_gib = 2
  disk_gib   = 40
}

# The second Server lists the same address. keepalived, kube-vip or MetalLB in layer 2 mode puts it on the interface of
# whichever Server holds it; the network only lets it through.
resource "phron_server" "db_standby" {
  name                = "db-2"
  location            = phron_private_network.backend.location
  operating_system_id = data.phron_operating_systems.all.operating_systems[0].id
  ssh_key_ids         = [phron_ssh_key.admin.id]
  private_network_ids = [phron_private_network.backend.id]

  private_network_allowed_addresses = {
    (phron_private_network.backend.id) = ["10.0.0.50"]
  }

  vcpus      = 2
  memory_gib = 2
  disk_gib   = 40
}
