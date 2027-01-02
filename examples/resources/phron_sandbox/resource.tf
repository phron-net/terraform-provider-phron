# A Sandbox that starts from a Sandbox Template, in a Location, with a size of its own and a
# lifetime of one day. Creating it waits until it is running. Naming template_version pins the
# version it starts from: a newer version of the template changes nothing until you set it, and
# then the Sandbox is replaced by a new one.
resource "phron_sandbox" "agent" {
  name                 = "agent-1"
  template_id          = "<sandbox template id>"
  template_version     = 1
  location             = "<location id>"
  vcpus                = 2
  memory_gib           = 4
  disk_gib             = 20
  idle_timeout_seconds = 900
  max_lifetime_seconds = 86400

  # With a computer template, in Germany: faster processors, at their own price.
  # cpu = "performance"

  # A Shared File System of the same Workspace and Location; every Sandbox that names it sees the same files.
  # file_systems = [{ file_system_id = phron_file_system.shared.id, path = "/shared" }]

  # A Private Network of the same Workspace and Location: the Sandbox reaches the Servers on it by their private
  # addresses. A firewall inside a Server must allow the addresses its connections come from, which are
  # private_network_gateway_addresses[phron_private_network.backend.id], to hand to the Server in its user_data.
  # private_network_ids = [phron_private_network.backend.id]

  # And back: the Servers and Sandboxes on the network connect to these TCP ports of the Sandbox, at
  # private_network_addresses[phron_private_network.backend.id]. Protect the app with a password.
  # private_network_ports              = { (phron_private_network.backend.id) = [5432] }
  # wake_on_private_network_connection = false

  # A request to one of its addresses wakes the paused Sandbox unless this is false.
  # wake_on_request = false
}
