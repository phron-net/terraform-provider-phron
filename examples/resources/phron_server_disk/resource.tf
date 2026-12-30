# For an A-MTS Server only. No backup covers the disk.
# The Server must be stopped while a disk is added or deleted.
resource "phron_server_disk" "data" {
  server_id = phron_server.web.id
  gib       = 500
}

# In Linux the new disk is /dev/disk/by-id/virtio-<serial>.
output "data_disk_serial" {
  value = phron_server_disk.data.serial
}
