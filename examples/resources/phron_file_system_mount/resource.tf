# Mount a Shared File System on a Server. The Server must be in the Shared File System's Location and must be stopped to attach and to
# detach: this provider does not stop it for you. The path defaults to /mnt/<the Shared File System's name>.
resource "phron_file_system_mount" "web" {
  file_system_id = phron_file_system.shared.id
  server_id      = phron_server.web.id
  # path = "/srv/shared" # optional: an absolute path, outside the system directories
}
