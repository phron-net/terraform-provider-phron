# What every Workspace of the Organization cost in November 2026, for an invoice run. Invoice only once month_complete
# is true: until then the amounts can still change.
data "phron_workspace_costs" "nov" {
  month = "2026-11"
}

# The amount of each Workspace, keyed by its id.
output "workspace_amounts" {
  value = { for w in data.phron_workspace_costs.nov.workspaces : w.workspace_id => "${w.amount} ${w.currency}" }
}
