data "phron_dedicated_storage_availability" "fsn1" {
  location = phron_dedicated_storage.archive.location
}

# Two more blocks for the storage, bought once when this resource is created.
# A storage never grows by itself, and a bought block cannot be returned:
# destroying this resource only forgets the purchase. To buy again later, add
# another phron_dedicated_storage_blocks resource; changing this one buys nothing.
resource "phron_dedicated_storage_blocks" "more" {
  dedicated_storage_id = phron_dedicated_storage.archive.id
  block                = reverse(data.phron_dedicated_storage_availability.fsn1.blocks)[0].key
  block_count          = 2
}
