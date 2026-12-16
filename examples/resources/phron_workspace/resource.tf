# A Workspace for one legal entity of the Organization: a reference from your own system (here, your customer's id)
# and a limit of 10 Servers. Resources name it with workspace_id (for example phron_server).
# Set suspended to true to suspend it: its Servers answer nothing until it is set back to false.
resource "phron_workspace" "entity_a" {
  name         = "entity-a"
  external_ref = "customer-1042"
  max_servers  = 10
  suspended    = false
}
