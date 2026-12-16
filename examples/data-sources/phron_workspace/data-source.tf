# A Workspace found by the reference it was created with (exactly one must have it).
data "phron_workspace" "entity_a" {
  external_ref = "customer-1042"
}

# Or by its id.
data "phron_workspace" "default" {
  id = "<workspace id>"
}

output "entity_a_id" {
  value = data.phron_workspace.entity_a.id
}
