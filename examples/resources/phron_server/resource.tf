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

  # series_code    = "A-MTS"
  # extra_disk_gib = [500] # extra hard disks (A-MTS only), billed per GiB per hour, covered by no backup; set at creation (later: phron_server_disk)
  # uplink = "10gbps" # a 10 Gbps uplink for a fee on top of the price; with no 10 Gbit room the Server runs on 1gbps and the apply warns
  # scheduled_disk_backups = true # a daily disk backup of the disk, billed hourly while enrolled
  # ipv6_reverse_dns = "mail.example.com" # the PTR record of the Server's IPv6 address; set it to match the AAAA record you publish

  # The Server tier is Lite, Standard ("shared") or Dedicated. A Lite Server is the lower-priced one: it shares processor
  # time like a Standard Server, and its memory may be slower under pressure.
  # It is sold only with a commitment of 18 months, paid up front and at no discount, which is bought with the Server
  # when it is created and cannot be added, changed or removed afterwards (a Server created without one never gets one).
  # Resizing a Lite Server to a size that adds vCPUs, memory or disk the Organization's commitments do not cover buys the
  # added units with a commitment of the same term; the plan shows the units and the amount, tax included.
  # tier       = "lite"
  # commitment = 18

  user_data = <<-EOT
    #cloud-config
    packages:
      - nginx
  EOT
}
