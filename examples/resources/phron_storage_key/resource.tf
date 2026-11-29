resource "phron_storage_key" "writer" {
  name         = "log-writer"
  preset       = "read_write_objects"
  bucket_names = [phron_storage_bucket.logs.full_name]
  location     = "fsn1"
}

# A key limited to one folder of a bucket.
resource "phron_storage_key" "team_a" {
  name     = "team-a"
  preset   = "read_write_objects"
  location = "fsn1"
  folders = [
    {
      bucket_name = phron_storage_bucket.logs.full_name
      prefix      = "team-a/"
    },
  ]
}
