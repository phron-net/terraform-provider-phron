data "phron_dedicated_storage_availability" "fsn1" {
  location = "fsn1"
}

# The blocks that can be bought now, largest first.
output "dedicated_storage_blocks" {
  value = data.phron_dedicated_storage_availability.fsn1.blocks
}
