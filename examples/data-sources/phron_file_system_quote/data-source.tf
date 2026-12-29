# The price of a 50 GiB cache in fsn1 for a new Shared File System, and whether one can be created now. Pass hourly_price as the
# accepted_hourly_price of phron_file_system: the plan then shows the price.
data "phron_file_system_quote" "new" {
  location       = "fsn1"
  cache_size_gib = 50
}

# The price of growing an existing Shared File System to 100 GiB. Its Workspace and Location apply.
data "phron_file_system_quote" "grow" {
  file_system_id = phron_file_system.shared.id
  cache_size_gib = 100
}
