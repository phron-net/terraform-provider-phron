resource "phron_storage_replication_rule" "logs" {
  source_bucket      = phron_storage_bucket.logs.full_name
  destination_bucket = phron_storage_bucket.logs_copy.full_name
}
