resource "phron_storage_location_replication" "all" {
  source_location      = "fsn1"
  destination_location = "hel1"
}

# Every bucket of a dedicated storage into the shared storage in Helsinki.
resource "phron_storage_location_replication" "dedicated" {
  source_dedicated_storage_id = phron_dedicated_storage.archive.id
  destination_location        = "hel1"
}
