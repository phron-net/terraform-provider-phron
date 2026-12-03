# Save a disk image from one of your own Object Storage buckets (raw or qcow2).
resource "phron_custom_operating_system" "golden" {
  name        = "golden-image"
  description = "Hardened base image"
  location    = "fsn1" # an id from data.phron_locations

  bucket_object = {
    bucket     = "images"
    object_key = "golden.qcow2"
  }

  cloud_init = true
  login_user = "ubuntu"

  timeouts = {
    create = "45m"
  }
}

# Other sources, exactly one per resource:
#
#   disk_backup = {
#     server_id      = phron_server.web.id
#     disk_backup_id = "..." # a READY on-demand disk backup of that Server
#   }
#
#   source_custom_operating_system_id = phron_custom_operating_system.golden.id # a copy, optionally in another location

resource "phron_server" "from_golden" {
  name                       = "web-2"
  location                   = phron_custom_operating_system.golden.location
  custom_operating_system_id = phron_custom_operating_system.golden.id
  ssh_key_ids                = [phron_ssh_key.admin.id]

  vcpus      = 2
  memory_gib = 2
  disk_gib   = max(40, phron_custom_operating_system.golden.min_disk_gib)
}
