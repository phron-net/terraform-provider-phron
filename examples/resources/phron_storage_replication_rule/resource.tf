resource "phron_storage_replication_rule" "logs" {
  source_bucket      = phron_storage_bucket.logs.full_name
  destination_bucket = phron_storage_bucket.logs_copy.full_name
}

# A copy at another S3-compatible provider. The bucket there exists, is empty and has versioning on.
resource "phron_storage_replication_rule" "away" {
  source_bucket                 = phron_storage_bucket.logs.full_name
  destination_bucket            = "my-logs-copy"
  destination_endpoint          = "https://s3.eu-central-003.example.com"
  destination_region            = "eu-central-003"
  destination_access_key_id     = var.other_access_key_id
  destination_secret_access_key = var.other_secret_access_key
}
