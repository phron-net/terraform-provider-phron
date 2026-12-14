resource "phron_server" "web" {
  name                = "web-1"
  location            = "fsn1" # an id from data.phron_locations
  operating_system_id = data.phron_operating_systems.all.operating_systems[0].id
  ssh_key_ids         = [phron_ssh_key.admin.id]

  tier       = "shared"
  vcpus      = 2
  memory_gib = 2
  disk_gib   = 40

  # own_prefix = true # buy an own IPv6 /64 (billed hourly) instead of the free /120 block;
  #                   # changing it later changes the Server's address and restarts it

  # uplink = "10gbps" # a 10 Gbps uplink for a fee on top of the price; with no 10 Gbit room the Server runs on 1gbps and the apply warns
  # scheduled_disk_backups = true # a daily disk backup of the disk, billed hourly while enrolled

  # tier = "lite" # the lower-priced tier: shares processor time like "shared", and its memory may be slower under pressure

  user_data = <<-EOT
    #cloud-config
    packages:
      - nginx
  EOT
}
