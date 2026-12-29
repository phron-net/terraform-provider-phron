# A Shared File System over a bucket of the Organization's Object Storage, with a 50 GiB cache. Creating it waits until it is
# active. Destroying it keeps the bucket and its objects. Servers in the same Location mount it with phron_file_system_mount.
resource "phron_storage_bucket" "uploads" {
  name     = "uploads"
  location = "fsn1" # an id from data.phron_storage_overview.this.locations
}

# The price in force for this cache size, as the plan shows it. The create, and a resize, are refused when it has changed
# by the time they run. Keep cache_size_gib here equal to the Shared File System's.
data "phron_file_system_quote" "shared" {
  location       = "fsn1"
  cache_size_gib = 50
}

resource "phron_file_system" "shared" {
  name                  = "shared"
  location              = "fsn1" # the Location of the bucket: fsn1 or hel1
  bucket                = phron_storage_bucket.uploads.full_name
  cache_size_gib        = 50 # 50 to 2040 in steps of 10, or 2048; changing it resizes in place
  accepted_hourly_price = data.phron_file_system_quote.shared.hourly_price
  accepted_currency     = data.phron_file_system_quote.shared.currency

  # Set to true, and apply, before a destroy that should go ahead while files are not yet copied to the bucket. Those files
  # are then deleted for good.
  discard_unexported_files = false
}
