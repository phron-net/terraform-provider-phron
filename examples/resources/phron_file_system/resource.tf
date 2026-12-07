# A File System over a bucket of the Organization's Object Storage, with a 50 GiB cache. Creating it waits until it is
# active. Destroying it keeps the bucket and its objects. Servers in the same Location mount it with phron_file_system_mount.
resource "phron_storage_bucket" "uploads" {
  name     = "uploads"
  location = "fsn1" # an id from data.phron_storage_overview.this.locations
}

resource "phron_file_system" "shared" {
  name           = "shared"
  location       = "fsn1" # the Location of the bucket: fsn1 or hel1
  bucket         = phron_storage_bucket.uploads.full_name
  cache_size_gib = 50 # 50 to 2040 in steps of 10, or 2048; changing it resizes in place
}
