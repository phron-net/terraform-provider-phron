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
#   url = {                       # a file Phron downloads: a vendor's cloud image, an ISO from a mirror
#     https_url = "https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2"
#     sha256    = "..."           # optional: the import fails if the file's SHA-256 differs
#   }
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

# An installer image: an ISO of at most 20 GiB in one of your own buckets. A Server
# boots it to install a system onto its own empty disk.
resource "phron_custom_operating_system" "windows_installer" {
  name     = "windows-11-installer"
  kind     = "install_media"
  location = "fsn1"

  bucket_object = {
    bucket     = "images"
    object_key = "windows-11.iso"
  }

  firmware = "uefi_secure" # "bios" (default), "uefi" or "uefi_secure"
  tpm      = true          # a virtual TPM 2.0, which Windows 11 needs
}

# The Server has an empty disk and boots the installer. It has no cloud-init, so no
# SSH key is installed (ssh_key_ids may be empty) and user_data is refused. Changing
# install_media_ids later attaches or detaches the image in place, in any power state.
resource "phron_server" "windows" {
  name              = "windows-1"
  location          = phron_custom_operating_system.windows_installer.location
  install_media_ids = [phron_custom_operating_system.windows_installer.id]
  ssh_key_ids       = []

  vcpus      = 4
  memory_gib = 8
  disk_gib   = 80
}

# A cloud image straight from its vendor, no bucket in between. A query string in the
# address (a signed URL's token) is used for the download and is never read back.
resource "phron_custom_operating_system" "debian" {
  name     = "debian-13"
  location = "fsn1"

  url = {
    https_url = "https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2"
  }

  cloud_init = true
  login_user = "debian"
}

# An installer ISO from a mirror, checked against the SHA-256 the mirror publishes (replace the placeholder).
resource "phron_custom_operating_system" "debian_installer" {
  name     = "debian-13-netinst"
  kind     = "install_media"
  location = "fsn1"

  url = {
    https_url = "https://cdimage.debian.org/debian-cd/current/amd64/iso-cd/debian-13.0.0-amd64-netinst.iso"
    sha256    = "0000000000000000000000000000000000000000000000000000000000000000"
  }
}
