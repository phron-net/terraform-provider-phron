# One Sandbox Template by id: its visibility, the size its Sandboxes start with and its published version.
data "phron_sandbox_template" "agent" {
  id = "<sandbox template id>"
}

output "agent_published_version" {
  value = data.phron_sandbox_template.agent.published_version
}
