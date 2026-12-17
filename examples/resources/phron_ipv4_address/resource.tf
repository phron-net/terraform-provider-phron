# An IPv4 Address of the default Workspace in fsn1, attached to a Server. Change server_id to move it to another
# Server of the same Workspace and Location; leave it out to keep the address unattached (it is billed while held).
resource "phron_ipv4_address" "mail" {
  location    = "fsn1"
  server_id   = phron_server.web.id
  reverse_dns = "mail.example.com"
}
