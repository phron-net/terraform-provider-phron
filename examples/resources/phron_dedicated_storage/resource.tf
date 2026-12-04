data "phron_dedicated_storage_quote" "fsn1" {
  location = "fsn1"
}

resource "phron_dedicated_storage" "archive" {
  name     = "archive"
  location = "fsn1"

  # The price you accept. The create fails if the price in force differs.
  accepted_monthly_fee = data.phron_dedicated_storage_quote.fsn1.monthly_fee
  accepted_currency    = data.phron_dedicated_storage_quote.fsn1.currency
}

resource "phron_storage_bucket" "backups" {
  name                 = "backups"
  dedicated_storage_id = phron_dedicated_storage.archive.id
}

resource "phron_storage_key" "backup_writer" {
  name                 = "backup-writer"
  preset               = "read_write_objects"
  bucket_names         = [phron_storage_bucket.backups.full_name]
  dedicated_storage_id = phron_dedicated_storage.archive.id
}
