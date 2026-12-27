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

  # A File System of the same Workspace and Location; every Sandbox that names it sees the same files.
  # file_systems = [{ file_system_id = phron_file_system.shared.id, path = "/shared" }]
}
