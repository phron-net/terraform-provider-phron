# A Sandbox Template made from an OCI image, for Sandboxes of 2 vCPUs and 4 GiB of memory. They are
# paused after 10 minutes without activity (the default). Creating it waits until its first version is
# published. Changing image publishes a new version in place: a phron_sandbox moves to it when its
# template_version names the new number.
resource "phron_sandbox_template" "agent" {
  name       = "agent-base"
  image      = "ghcr.io/example/agent:1.4"
  vcpus      = 2
  memory_gib = 4
  disk_gib   = 10

  # The Private Networks its Sandboxes are attached to unless a Sandbox says otherwise.
  # private_network_ids = [phron_private_network.backend.id]
}
