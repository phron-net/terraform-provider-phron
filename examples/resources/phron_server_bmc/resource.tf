resource "phron_server_bmc" "node" {
  server_id = phron_server.node.id

  # Change any value to rotate the password without turning the BMC off.
  rotate_triggers = {
    rotated = "2026-12"
  }
}

# For a bare-metal tool that takes a BMC address:
#   bmc.address = "redfish-virtualmedia+https://${phron_server.node.id}.bmc.phron.net/redfish/v1/Systems/1"
output "bmc_address" {
  value = phron_server_bmc.node.address
}
