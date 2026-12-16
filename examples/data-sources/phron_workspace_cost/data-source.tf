# What one Workspace cost per day and per Service from the 1st to the 30th of November 2026. A line with
# provisional = true is usage not yet final: it can still change.
data "phron_workspace_cost" "entity_a" {
  workspace_id = "<workspace id>"
  from_date    = "2026-11-01"
  to_date      = "2026-11-30"
}
