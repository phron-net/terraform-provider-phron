# Changelog

## 0.67.0

- `phron_sandbox` takes `wake_on_request`: whether a request to a preview URL or the stable name of a paused Sandbox wakes it. While it is false the addresses stay as they are, and answer again once the Sandbox is resumed. Left out, it is true for a new Sandbox, as before. Changed in place.
- Requires `github.com/phron-net/api` v0.202.0.

## 0.66.0

- Extra disks for a Server: the new `phron_server_disk` resource adds a disk to a stopped Server and deletes it (import as `<server id>/<disk id>`), and `phron_server` takes `extra_disk_gib` to create a Server with up to 8 of them, 10 to 10240 GiB each. They are hard disks, billed per GiB per hour, are offered for A-MTS Servers only (I-SPR and A-RPH Servers refuse them), and no backup covers them.
- `phron_server` reports its disks in the read-only `extra_disks`.
- `phron_server_quote` takes `extra_disk_gib` and reports `extra_disks_offered`.
- Requires `github.com/phron-net/api` v0.201.0.

## 0.65.0

- `phron_storage_location_replication` works with dedicated storage: `source_dedicated_storage_id` copies every bucket of a dedicated storage, and `destination_dedicated_storage_id` copies into one. `source_location` and `destination_location` are now optional; set exactly one of each pair. Existing configurations are unchanged.
- `phron_storage_replication_rule` copies to a bucket at another S3-compatible provider: `destination_endpoint`, `destination_region`, `destination_access_key_id` and `destination_secret_access_key`.
- Requires `github.com/phron-net/api` v0.201.0.

## 0.64.0

- `phron_storage_replication_rule` works with dedicated storage: `source_dedicated_storage_id` and `destination_dedicated_storage_id` name the dedicated storage a bucket is in. Left out, the bucket is in shared storage, as before.

## 0.63.0

- New resource `phron_storage_replication_rule`: copies one bucket into another bucket of the same Workspace, in another location or the same one.
- New resource `phron_storage_location_replication`: copies every bucket of one location into another, and every bucket made there later.
- Requires `github.com/phron-net/api` v0.196.0.

## 0.62.0

- A Performance Devbox (`cpu = "performance"`) can have 24 vCPUs, with 48, 72 or 96 GiB of memory.
- `disk_gib` of a `computer` `phron_sandbox` can be up to 240 GiB (it was 160), at most 33 GiB for each vCPU.

## 0.61.0

- `phron_sandbox` has three new read-only attributes about an unexpected stop, for 7 days after it: `stopped_unexpectedly_at`, `files_as_of` when its files are older than that stop, and `files_may_be_missing` when some of the latest changes may be gone.
- Requires `github.com/phron-net/api` v0.188.0.

## 0.60.0

- A `code` `phron_sandbox` or `phron_sandbox_template` can have 24 vCPUs, with 48, 72 or 96 GiB of memory.

## 0.59.0

- `phron_sandbox` takes `private_network_ports`: for each Private Network, by id, the TCP ports the Sandbox accepts connections on from the Servers and Sandboxes on it, at most 16. The new read-only `private_network_addresses` holds the Sandbox's IPv4 address on each. `wake_on_private_network_connection` says whether such a connection wakes a paused Sandbox. All change in place.
- Requires `github.com/phron-net/api` v0.184.0.

## 0.58.0

- `disk_gib` of a `code` Sandbox or template can be 2 GiB (it was 4 or more). Left out, it is still 4.
- File Systems are now called Shared File Systems in the descriptions and documentation. The resource, data source and argument names stay.
- A Sandbox from a `computer` class template is called a Devbox in the descriptions.

## 0.57.0

- `phron_sandbox` takes `cpu`: `performance` runs a Sandbox from a `computer` template on the Performance tier, which has faster processors and its own price, in Germany. Left out, it is `standard`, and the attribute reports the tier. Changing it replaces the Sandbox.
- Requires `github.com/phron-net/api` v0.180.0.

## 0.56.0

- `phron_sandbox` takes `private_network_ids`, the Private Networks whose Servers it reaches, at most 4. It changes in place, on a running and on a paused Sandbox. Left out, the Sandbox has its template's; `[]` is none, and removing the argument leaves what is attached. The new read-only `private_network_gateway_addresses` holds, for each network, the addresses a Server's firewall must allow.
  One apply cannot both detach a network and delete it unless the `phron_private_network` has `create_before_destroy` (Terraform deletes before it updates).
- `phron_sandbox_template` takes `private_network_ids` too (changing it replaces the template), and the data source reports it.
- The description of `phron_private_network` says that Sandboxes can be attached to a Private Network, and that destroying one needs them detached or deleted too.
- Fixed in the description of `phron_sandbox`'s `egress_rules`: the most specific rule that matches decides, not the first.

## 0.55.0

- A `code` Sandbox or template with 16 vCPUs can have a disk of up to 640 GiB: 40 GiB for each vCPU at every size.

## 0.54.0

- `phron_sandbox_template`: `repository.secret` names the Workspace Secret that reads a private repository.
- `phron_sandbox`: the `stable_name` text says that a deleted Sandbox's name can be taken again by a Sandbox of the same Workspace.
- Requires `github.com/phron-net/api` v0.175.0.

## 0.53.0

- `phron_sandbox_template` takes `repository` (`url`, `ref`, `devcontainer_path`): a version built from the devcontainer.json of a public Git repository, for class `computer`. A change to it publishes a new version in place.
- `phron_sandbox_template` takes `replace_oldest_unused`: with 20 versions kept, a publish removes the oldest one that nothing uses instead of being refused.

## 0.52.1

- Destroying a `phron_sandbox` whose disk is being saved as a template waits until the Sandbox is gone. It used to end in an error after 10 minutes.

## 0.52.0

- `file_systems` also on a Sandbox of class `computer` (a Devbox).
- Requires `github.com/phron-net/api` v0.169.0.

## 0.51.0

- `phron_sandbox` and `phron_sandbox_template` of class code take `file_systems`: up to 4 of your File Systems, each with a `path` and `access` (`read_write`, the default, or `read_only`). The `phron_sandbox_template` data source reports it.
- On `phron_sandbox` a change is applied in place: a running Sandbox is paused, changed and resumed, which keeps its own files and starts its programs again. Left out, the Sandbox has its template's; `[]` is none. On `phron_sandbox_template` a change replaces the template.
- `phron_sandbox` reports `resume_refused_by_file_system_id`: the File System that kept the last resume from running.
- Requires `github.com/phron-net/api` v0.166.0.

## 0.50.0

- A `code` Sandbox or template can have a disk of up to 40 GiB for each vCPU, at most 320 GiB.

## 0.49.0

- A `code` Sandbox or template can have 16 vCPUs with 32, 48 or 64 GiB of memory, and a disk of up to 176 GiB.
- `disk_gib` of a `phron_sandbox` from the `computer` template can be larger than the disk its size includes; `computer` Sandboxes also come with 8 vCPUs and 32 GiB.
- The documentation gives the full address `registry.opentofu.org/phron-net/phron`, which Terraform and OpenTofu both find.

## 0.48.0

- `phron_sandbox` and `phron_sandbox_template` have `disk_gib`, the disk in GiB (4 to 22 for each vCPU). Left out, a template's disk is 4 and a Sandbox has its template's. Changing it replaces the resource. The data source `phron_sandbox_template` reports it.
- A new `code` Sandbox or template comes in 1, 2, 4 or 8 vCPUs with 2, 3 or 4 GiB of memory for each.

## 0.47.2

- The documentation of `phron_sandbox` and `phron_sandbox_template` describes the `computer` class: a virtual machine with its own kernel, started from Phron's ready `computer` template in fixed sizes.

## 0.47.1

- The provider's documentation says that an individual account has API clients too, and what such a client cannot do.

## 0.47.0

- `phron_server` has a read-only attribute `resize_given_up_at`: when the last resize was given up, so that the Server runs on with its previous size. It is read on each refresh and is empty after another resize, and after 7 days.
- `phron_sandbox`'s `state_reason` also names `files_lost`, `saved_state_too_old` and `saved_state_unchecked`.

## 0.46.3

- The description of `phron_server` says how long each kind of disk backup of a destroyed Server can be restored: an on-demand one for seven days after the destroy, a scheduled one until seven days after it was taken, a "Before restore" copy until it expires. A Server deleted because the balance ran out keeps only a disk backup that is the only copy of its disk.

## 0.46.2

- A disk backup whose data was found damaged cannot be the `disk_backup` source of a `phron_custom_operating_system`: the create is refused.

## 0.46.1

- The description of `memory_gib` says that a Server series can sell a range of memory for a vCPU count, not only fixed figures.

## 0.46.0

- `phron_server` has four read-only attributes about its disk: `disk_missing` (null when it was not checked), `failed_restore_reason`, `failed_restore_ended_at` and `failed_restore_disk_backup_id`, set when the Server's last restore did not succeed. They are read on each refresh.
- Requires `github.com/phron-net/api` v0.124.0.

## 0.45.1

- `phron_sandbox` reports `state_reason = "resume_failed"` for a paused Sandbox whose resume could not run; it stays paused and keeps its files. 0.45.0 reports it as `unspecified`.
- The description of `state_reason` lists every value and what it means.
- Requires `github.com/phron-net/api` v0.111.0.

## 0.45.0

- New resource `phron_sandbox`: a Sandbox started from a Sandbox Template (`template_id`) in a Location, in a Workspace (`workspace_id`, default Workspace when left out), with optional `vcpus` and `memory_gib` (given together), `template_version` (the newest published version when left out; the attribute reports the number used), `idle_timeout_seconds`, `max_lifetime_seconds` and `paused_retention_seconds`. Creating waits until the Sandbox is running (a Sandbox that ends quarantined or deleted instead is an error and stays in the state tainted); destroying deletes it and its state and waits until it is gone. The name, template, template version, Location, Workspace and size are fixed at creation, so changing one replaces the Sandbox, which is how a new template version reaches a long-lived agent Sandbox; the three timeouts change in place, and removing `max_lifetime_seconds` removes the lifetime. `state` and `state_reason` follow the Sandbox as it pauses and resumes by itself and are not a difference to apply. Import by id.
- New resource `phron_sandbox_template` and data source `phron_sandbox_template`: a Sandbox Template from an OCI image (`image`) or a Dockerfile of at most 64 KiB (`dockerfile`), with the class (`code`; `computer` is not available yet), `vcpus`, `memory_gib`, `idle_timeout_seconds` and default egress action (`egress_default`, `allow` or `deny`) its Sandboxes start with. Creating it waits until its first version is published; changing `image` or `dockerfile` publishes a new version in place, and `published_version` moves to its number. A private image is pulled with `registry_username` and a write-only `registry_password`. Import by id.
- `phron_sandbox` takes an egress policy (`egress_default`, `egress_rules`) and a stable name (`stable_name`, `stable_name_auth`; `stable_name_url` and the sensitive `stable_name_token` are reported).
- Requires `github.com/phron-net/api` v0.107.0 (the Sandbox calls).

## 0.44.2

- The description of `phron_server` no longer says that destroying a Server deletes its disk backups for good. Destroying a Server leaves its disk backups restorable for seven days, and a new Server can start from one (`restore_from_disk_backup_id`); after that they are deleted. A Server deleted because the balance ran out loses its disk backups at once. Documentation only; no change to what the provider does.
- Requires `github.com/phron-net/api` v0.103.0, unchanged from 0.44.1.

## 0.44.1

- The `phron_server_bmc` example and its docs describe the virtual BMC's use for bare-metal provisioning tools without naming one. No change to what the provider does.
- Requires `github.com/phron-net/api` v0.103.0, unchanged from 0.44.0.

## 0.44.0

- `phron_server_quote` answers the own /64 a Server with `own_prefix = true` would take back in its Location: `own_prefix_coming_back` (its `prefix` and `comes_back_until`, in UTC; null while the Organization's pool there is empty), the /64 a plain purchase takes back free. It also answers `own_prefix_switch_price`, the one-time switch fee of a fresh own /64 (`fresh_own_prefix` of `phron_server`), empty while none is priced. Both are read-only; the quote changes nothing.
- Requires `github.com/phron-net/api` v0.103.0, unchanged from 0.43.0.

## 0.43.0

- `phron_server` takes `fresh_own_prefix` (default `false`), set when the Server is created with `own_prefix = true` or in the update that sets `own_prefix` from `false` to `true`. A purchase of an own /64 first takes back the /64 that your organization's Servers let go in the same location within the last ten days, the most recently released first, free; `fresh_own_prefix` asks for a new /64 instead: the one that would have come back is given up for good, and the one-time switch fee is billed once to the Workspace. With no /64 to take back, the purchase is a plain one and costs nothing. With `own_prefix` false, or on a Server that already has its own /64, the flag has no effect. The API does not report it, so the state keeps the value you set, and changing it alone changes nothing in Phron.
- Requires `github.com/phron-net/api` v0.103.0.

## 0.42.1

- The descriptions of `phron_server`'s `ipv6_reverse_dns` and `phron_ipv4_address`'s `reverse_dns` say that an organization can change reverse DNS names five times an hour, IPv6 and IPv4 names together; a further change fails with a message that says how many minutes to wait. No behaviour change of the provider.

## 0.42.0

- `phron_server` takes `ipv4_address_ids` (List of String, default empty): the ids of IPv4 Addresses the Workspace already holds (`phron_ipv4_address.id`), in the Server's location and attached to no Server, attached at creation before the `new_ipv4_addresses` ones; the first is the main IPv4, eight at most in all. The Server is created with all of them or none. Set at creation only: a change on an existing Server is refused when the plan is made, as `new_ipv4_addresses` is.
- `phron_server` takes `delete_ipv4_addresses` (default `false`): a destroy that also deletes the Server's attached IPv4 Addresses, those bought with `new_ipv4_addresses` included. The default keeps them, held and billed. Set it and apply before the destroy.
- `phron_ipv4_address` takes `fresh` (default `false`, set at creation). A purchase first gives back the addresses your organization deleted in the same location within the last ten days, free; `fresh` asks for a new address instead, at the one-time switch fee.
- Requires `github.com/phron-net/api` v0.98.0.

## 0.41.2

- Requires `github.com/phron-net/api` v0.97.0, where the Object Storage state enum is named `StorageState` (its values `STORAGE_STATE_*`). The `state` attribute of `phron_storage_overview` and `phron_dedicated_storage` keeps its words (`active`, `provisioning`, `not_created`, and the rest). No behaviour change.

## 0.41.1

- The descriptions of `phron_server`'s `user_data` and `phron_custom_operating_system`'s `cloud_init` no longer give a named operating system as the example of a system without cloud-init; they say a system with its own configuration agent, and a configuration document in the system's own format. No behaviour change.

## 0.41.0

- Every Server may buy its own IPv6 /64 (`own_prefix = true`) at any size, on demand: the vCPU threshold is gone. `phron_server_quote` answers `own_prefix_eligible` true wherever the currency has a rate for an own /64. A Server below the old threshold can now buy one, and a resize or series change no longer removes a bought /64: it keeps it until `own_prefix` is `false`, which gives it up (the Server then gets a /120 block, with a new address). The apply no longer refuses a shrink or a series change that keeps `own_prefix = true`.

## 0.40.2

- The `reverse_dns` description of `phron_ipv4_address` says that, while no name is set, the API reports none, so the attribute is empty and the provider's default name applies: "Leave it out, or set it to \"\", for no name: the provider's default name applies." It no longer says the address keeps a generic name. No behaviour change.
- The descriptions of `server_id` and `is_main` no longer say the guest takes a change at its DHCP renewal: the Server takes an attached address at its next restart. Use this version rather than 0.40.1 for the wording; the 0.40.0 and 0.40.1 entries below keep what they said.

## 0.40.1

- Fix: a `phron_ipv4_address` created with a `reverse_dns` name and a `server_id` in the same apply failed with "Provider produced inconsistent result after apply", because the name the API set after the attach was not kept in the state. The address was held and attached; the next apply would have changed it in place. Use this version rather than 0.40.0.

## 0.40.0

- New resource `phron_ipv4_address`: a public IPv4 address that a Workspace holds in one Location, billed for every hour it is held, attached or not. It takes `location` (replaces the address when changed), `workspace_id` (the default Workspace when left out, replaces it when changed) and `server_id`, which attaches, moves or detaches the address in place: the first address attached to a Server is its main IPv4, and the guest takes the change at its next DHCP renewal or a restart. `reverse_dns` sets the address's reverse DNS name (PTR record); `""` goes back to the generic name the provider gives it. It reports `address`, `is_main` and `state` (`held`, or `retired` while Phron keeps the address back). Destroying the resource detaches the address and deletes it, for good. `terraform import` takes the address's id.
- `phron_server` takes `new_ipv4_addresses` (0 to 8, default 0): the number of addresses bought in the Server's location and attached at creation, the first one main. The Server is created with all of them or none. It is set at creation only: a change on an existing Server is refused when the plan is made, and never replaces the Server. Those addresses are not managed by Terraform after the create: destroying the Server detaches them and keeps them, billed. Manage them as `phron_ipv4_address` resources (import each by its id), or delete them with `phron ipv4 delete`.
- `phron_server` reports `ipv4_addresses`: the addresses attached to the Server, main first, empty for a Server with none.
- Requires `github.com/phron-net/api` v0.87.0 (the IPv4 Address calls, `Server.ipv4_addresses` and `CreateServerRequest.new_ipv4_addresses`).
- Minimum versions for IPv4 Addresses: this provider 0.40.0, with `phron-cli` 0.7.0 for the same commands on the command line.
- The reverse DNS name of an IPv4 address is set on `phron_ipv4_address.reverse_dns`, not on the Server.

## 0.39.0

- `phron_server` takes `ipv6_reverse_dns`: the reverse DNS name (PTR record) of the Server's IPv6 address, for example `"mail.example.com"`. It is set after the Server runs and changed or removed in place, without a restart: leave it out, or set it to `""`, for no name (an IPv6 address with no name has no PTR record). A name is dot-separated labels of 1 to 63 ASCII letters, digits and hyphens, at most 253 characters and not an IP address; one trailing dot is allowed and ignored, and the plan checks the rule before anything is called. `terraform import` reads the name back. A new name can take a few minutes to show everywhere, since resolvers cache answers. A Server whose address is built by the system itself from its MAC (an installer, or a Custom Operating System without cloud-init, on an own /64) does not use the named address. A locked or failed Server refuses the change.
- Requires `github.com/phron-net/api` v0.85.0 (`SetServerIpv6ReverseDns` and `Server.ipv6_reverse_dns`).
- Minimum version for the IPv6 reverse DNS name: this provider 0.39.0. The reverse DNS name of an IPv4 address belongs to the IPv4 Address resource, which does not exist yet.

## 0.38.0

- The `phron_storage_overview` data source has a new attribute `egress_internet_free_stored_ratio`: since 2026-12-15, 1 Gbps Object Storage egress to the internet is free up to this multiple of the data stored (3, that is "3"), as the average over each UTC calendar month and per billing account; `price_per_tb_egress_internet` applies only above it. The average is known when the month ends, so the allowance is exact only then. It is empty when the allowance is a fixed amount or there is none.
- `egress_internet_free_gb` is the fixed part of the allowance and is now 0 while the allowance is the multiple above; `egress_internet_bytes_this_month` is still raw bytes before the allowance.
- Requires `github.com/phron-net/api` v0.81.0 (unchanged: it carries `egress_internet_free_stored_ratio`).

## 0.37.0

- `phron_ssh_key` takes `workspace_id`: the key is saved in that Workspace (leave it out for the Organization's default Workspace; changing it replaces the key). A Server takes the keys of its own Workspace, and the same key may be saved in each Workspace. A key of another Workspace fails as "No such SSH key.", also in a Server's `ssh_key_ids`. Keys saved before Workspaces belong to the Organization's default Workspace, which is what `terraform import` reads.
- Requires `github.com/phron-net/api` v0.81.0 (SSH keys carry `workspace_id`).

## 0.36.0

- `phron_workspace` takes `suspended` (default `false`): `true` suspends the Workspace and `false` resumes it. A suspended Workspace's Servers answer nothing on the network until it is resumed (their disks and addresses are kept), and it refuses a new Server, load balancer, File System, Private Network or Object Storage bucket with "This Workspace is suspended.". Deleting a Server, changing its firewall, and starting, stopping or rebooting it still work. `state` is still what the API reports, and `terraform import` reads the suspension back.
- A Server that its Workspace refuses (the Workspace's Server cap, or a suspended Workspace) fails its create or resize with the API's sentence, for example "This Workspace allows 1 Server." (or "This Workspace allows 2 Servers." for two), unchanged.
- New data source `phron_workspace_costs`: what every Workspace of the Organization cost in one UTC month (`month`, written "YYYY-MM"), read through every page of the API's list. It gives `rated_through`, `month_complete`, the `totals` per currency and one `workspaces` line per Workspace and currency, with the amounts per Service. Invoice once `month_complete` is true: until then the amounts can still change. Amounts are decimal strings, before tax.
- New data source `phron_workspace_cost`: what one Workspace cost per UTC day and per Service from `from_date` to `to_date` (both included, at most 366 days).
- Requires `github.com/phron-net/api` v0.80.0 (`WorkspaceService`, unchanged).
- Minimum versions for Workspaces: this provider 0.36.0, with `phron-cli` 0.5.0 for the same commands on the command line.

## 0.35.0

- New resource `phron_workspace`: a Workspace of the Organization, the unit that holds billable resources and is paid by one billing account. It takes `name`, `external_ref` (your own reference, for example your customer's id in your billing system, which the data source finds the Workspace by) and `max_servers` and `max_vcpus` (0, the default, for no limit), and reports `id`, `slug`, `is_default` and `state` (`active` or `suspended`; the resource does not suspend or resume a Workspace). A rename, a reference change or a limit change is applied in place, and `terraform import` takes the Workspace's id. The default Workspace cannot be deleted. Destroying a Workspace needs it empty: Terraform destroys the resources that name it first.
- New data source `phron_workspace`: one Workspace, found by its `id` or by its `external_ref`. It is an error when no Workspace, or more than one, has the reference.
- Requires `github.com/phron-net/api` v0.80.0 (`WorkspaceService`).
- Minimum versions for Workspaces: this provider 0.35.0, with `phron-cli` 0.4.0 for the same commands on the command line.

## 0.34.0

- The `phron_server_quote` data source has a new attribute `server_fee_hourly_price`: the Dedicated Server fee's part of `hourly_price`, an hourly fee per Dedicated Server of a series that has one, the same at every size ("0" for a Shared or Lite Server, and for a series without a fee). `hourly_price` includes it. A commitment does not cover the fee; the `commitment` description says so.
- Requires `github.com/phron-net/api` v0.76.0.

## 0.33.4

- `commitment` takes 18 or 24 months (it took 18 or 36): Phron retired the 36-month commitment and sells a 24-month one at 10% off in every product from 2026-12-15T19:00Z. A configuration with `commitment = 36` now fails when it is validated; set `commitment = 24`. The `commitment` description and `docs/resources/server.md` say so. A Lite Server is still sold on 18 months only.
- Requires `github.com/phron-net/api` v0.73.0 (unchanged).

## 0.33.3

- A Server's `commitment` is read from the API: the term its create order was bought with (18 months for a Lite Server). `terraform import` of a Lite Server now sets `commitment = 18`, so the Server plans without a change and without a "commitment is set at creation only" error. A Server created before the API reported the term keeps the value in its state, and on import it has none.
- The `commitment` description and `docs/resources/server.md` say the API reports the term back.
- Requires `github.com/phron-net/api` v0.73.0 (`Server.commitment_term_months`, optional, unset without a commitment at create).

## 0.33.2

- A Lite Server is sold on an 18-month commitment only: a Lite Server (`tier = "lite"`) with `commitment = 36` is refused at validate, before any call to the API, and the error says to set `commitment = 18`. The error for a Lite Server with no commitment says the same. Standard and Dedicated Servers still take 18 or 36 months. The `commitment` description and the example say so.
- Requires `github.com/phron-net/api` v0.70.0 (unchanged).

## 0.33.1

- Fix: the refusal of a commitment said that buying one needs "an API client whose Role manages billing", which was wrong. A create or a resize whose API client's Role does not allow buying a commitment now fails with "Your role does not allow buying a commitment. Ask an Admin of your Organization.", the sentence the console shows, and the plan of a Lite resize that would buy one warns with the same sentence; nothing is created, resized or charged. The `commitment` description and the 0.32.0 and 0.33.0 entries below said the same wrong thing and are corrected.
- A new Server in an Organization that has no billing account yet is no longer told that its Role does not allow buying: it fails with "This Organization has no billing account yet.".
- Requires `github.com/phron-net/api` v0.70.0 (unchanged).

## 0.33.0

- Resizing a Lite Server (`tier = "lite"`) to a size that adds vCPUs, memory or disk that the Organization's commitments do not cover now buys the added units with a commitment of the Server's `commitment` term (18 or 36 months), paid up front when the resize is applied. The plan shows what is bought: a warning with the units and the amount, tax included. The apply asks for the price again and buys at the price quoted then, so the amount can differ if the price changed after the plan. The resize and the purchase are one operation, and the apply waits up to 15 minutes until it is final. When the purchase is refused the Server keeps its size, nothing is charged, and the apply fails with the reason; when the price or the terms changed, it says to apply again so the new terms are quoted. An order that is still open when the wait ends fails the apply and names the order and the Server: the state holds the Server as Phron reports it, and an apply is refused while the order is open, so no second commitment is bought. Refresh the state (`terraform apply -refresh-only`) once the order is final. When the commitments already cover what the resize adds, none is bought and the apply warns. A shrink, a resize that adds nothing uncovered, and a resize of a Standard or Dedicated Server buy nothing. A Lite resize that needs a commitment and has none in the configuration fails when the plan is made. Buying a commitment needs an API client whose Role allows buying one; without that the apply fails before the Server is resized.
- A commitment cannot be added to a Server that was created without one, a Lite Server included, and this now fails when the plan is made. The 0.32.0 exception that only recorded the term in the state is removed. Changing or removing the commitment of a Server that exists still fails when the plan is made, and none of these changes replaces the Server.
- The `tier` description names the Server tier (Lite, Standard or Dedicated).
- Requires `github.com/phron-net/api` v0.70.0 (unchanged).

## 0.32.0

- `phron_server` takes `commitment` (18 or 36): the term in months of a commitment that is bought with the Server when it is created, paid up front. A Lite Server (`tier = "lite"`) is sold only with one, at no discount, so a configuration with `tier = "lite"` and no `commitment` now fails when it is validated, and says to set `commitment = 18` or `commitment = 36`. The apply quotes the commitment, creates the Server and buys the commitment as one operation, and waits up to 15 minutes until the operation is final. When the purchase is refused nothing is created or charged, the apply fails with the reason, and no Server is left in the state; when the price or the terms changed after they were quoted, the error says to apply again so the new terms are quoted. When the Organization's commitments already cover the Server, none is bought and the apply warns. An order that is still pending when the wait ends fails the apply and names the order and the Server: the Server is recorded in the state as tainted, so run `terraform untaint` on it once it runs and its commitment is held, or the next apply replaces it. Buying a commitment needs an API client whose Role allows buying one; without that the apply fails before creating anything.
- A commitment is set at creation only. Adding, changing or removing it on a Server that exists fails when the plan is made and never replaces the Server, because a commitment keeps running when its Server is deleted; a change that replaces the Server for another reason (a new `tier`, for one) buys the commitment with the new Server. The value is kept in the state as configured: the API did not report it back (from 0.33.3 it does: see that entry). A Lite Server that exists with no commitment in its state (one imported, or created before a Lite Server needed one) may be given the term it was bought with: the value is only recorded and nothing is bought.
- Requires `github.com/phron-net/api` v0.70.0.

## 0.31.0

- `phron_server` and the `phron_server_quote` data source take `tier = "lite"`, the third vCPU kind. Lite vCPUs share processor time like `shared` ones at a lower price, and a Lite Server's memory may be slower under pressure on its host. As with the other tiers, a Server keeps its tier: changing it replaces the Server.
- Requires `github.com/phron-net/api` v0.67.0.

## 0.30.0

- The provider now signs in at `https://api.phron.net/oauth/token` with only the client ID and secret. The provider settings `project_id` and `scope` and the environment variables `PHRON_PROJECT_ID` and `PHRON_SCOPE` are removed; a configuration that sets them must drop them. `token_url` / `PHRON_TOKEN_URL` stay.

## 0.29.0

- `phron_server` takes `private_network_boot_urls`: for each Private Network in `private_network_ids`, the boot URL the Server's firmware downloads when it boots from the network on that interface, for a boot server of yours on the network (`http://`, `https://` or `tftp://`, a host, at most 255 bytes, no user name or password, for example `http://10.0.0.2/boot.ipxe`). The network's own DHCP answer carries it, so the boot server needs no DHCP of its own. It is set once the Server runs and offered from the Server's next start (a network boot through the Server's virtual BMC starts it). The Server's firmware tries its public interface first, which can add a minute or two. An empty string, or a network left out of the map, keeps no boot URL; a refresh reads it back for the networks the configuration names.
- Requires `github.com/phron-net/api` v0.55.0.

## 0.28.0

- New resource `phron_server_bmc`: a Server's virtual BMC, a Redfish endpoint for bare-metal provisioning tools (power, one-time boot device, virtual media). Creating it turns the BMC on and destroying it turns it off; `server_id` replaces it. `address` is the Redfish service root (`https://<server id>.bmc.phron.net/redfish/v1/`), `username` the login name, and `password` (sensitive) the password the API returns once, kept in the state. Any change of `rotate_triggers` issues a new password without turning the BMC off. Import: by the Server id; the password is not readable from the API, so rotate it after an import.
- Requires `github.com/phron-net/api` v0.54.0.

## 0.27.0

- New resource and data source `phron_load_balancer`: a Phron Load Balancer, a TCP load balancer with one public IPv6 address of its own for as long as it exists, that spreads connections over Servers of its Workspace and Location. `name`, `type` (`lb11`, `lb21`, `lb31`), `algorithm` (`round_robin`, `least_connections`, `source_hash`), the `listener` blocks (port, target port, PROXY protocol, health check) and `target_server_ids` change in place; `location` and `workspace_id` replace it. Creating it waits until it is active. The address (`ipv6_address`) is fixed for its life. Destroying it gives the address up and leaves the target Servers as they are. Import: by its id. The data source reads one load balancer by `id`.
- Requires `github.com/phron-net/api` v0.51.0.

## 0.26.0

- `phron_server` takes `private_network_allowed_addresses`: for each Private Network in `private_network_ids`, up to 16 extra addresses the Server's interface on that network may send from and receive at, so keepalived, kube-vip or MetalLB in layer 2 mode can move a shared address between Servers (list the same address on each Server that may hold it). It is set once the Server runs and changes in place, on a running Server too, with no restart; the platform does not set the address up in the guest. An address the platform refuses (outside the network's ranges, the network, broadcast or gateway address, or an address a Server has) fails the apply with a sentence that names it. A refresh reads it back for the networks the configuration names, and shows an allowed address added outside Terraform as a difference.
- Fix: an in-place update that changed only the allowed addresses failed after it was applied with "provider still indicated an unknown value for phron_server.state" (the change itself had been made); the Server is now read back.
- Requires `github.com/phron-net/api` v0.46.0.

## 0.25.1

- Documentation only. `phron_dedicated_storage`'s `state` example is now `frozen`, the state the API uses where it used `writes_blocked`. `phron_file_system`'s `discard_unexported_files` says that a file whose data had not been copied can remain in the bucket as an empty object.
- Requires `github.com/phron-net/api` v0.44.0 (unchanged).

## 0.25.0

- `phron_file_system` takes `accepted_hourly_price` and `accepted_currency`, both required, as `phron_dedicated_storage` takes its fee: the create, and a resize (a change of `cache_size_gib`), are refused when the price in force differs from the one accepted. A change of the accepted price alone only updates the state. Read the price with the new data source `phron_file_system_quote` (its `hourly_price` is the value to pass; the plan shows it).
- `phron_file_system` takes `discard_unexported_files` (default `false`). With `true`, destroying the File System deletes the files that are not yet copied to the bucket; they exist only in the cache, so they are lost. The bucket and the files already in it are kept. Without it, a destroy waits until those files are copied, and the API refuses it while they are not. The destroy reads the value from the state: set it to `true` and apply before the destroy.
- A create of `phron_file_system` that the API refuses because a File System being deleted still holds the name or the bucket is sent again until that File System is gone, for up to 20 minutes, and then fails with the reason.
- Fix: `workspace_id = ""` on `phron_file_system`, `phron_private_network`, `phron_server` and `phron_custom_operating_system` is refused at plan time. It used to pass the plan and then fail the apply with "inconsistent result". Leave the argument out for the default Workspace.
- A shrink of `phron_file_system` can take up to two hours: it first waits for the files not yet copied to the bucket to be copied, then moves the cache onto smaller disks while the File System runs.
- Requires `github.com/phron-net/api` v0.44.0. In that version a File System's `stopped` state comes from a spending limit or a missing paying account, and a used-up balance removes the File System at once.

## 0.24.0

- New resources `phron_file_system` and `phron_file_system_mount`: a Phron File System, one shared file tree with file locks and in-place writes over a bucket of Object Storage, and its Mounts on Servers of the same Workspace and Location. A File System is made over an existing bucket and waits until it is active. `cache_size_gib` resizes it in place (50 to 2040 GiB in steps of 10, or 2048); a shrink the files would not fit is refused. Destroying it removes the cache and keeps the bucket and its objects, and it is refused while files are not yet copied to the bucket. A Mount is attached to a stopped Server, at `/mnt/<name>` unless `path` says otherwise; this provider does not stop a Server, so the apply is refused for a running one. Destroying a Mount also takes the Server off the File System's Private Network, so the File System can be destroyed after it. Import: `phron_file_system` by its id, `phron_file_system_mount` by `<file system id>/<mount id>`.
- Requires `github.com/phron-net/api` v0.42.0.

## 0.23.0

- `phron_server` `install_media_ids` changes in place: adding an installer image attaches it and removing one detaches it, in any power state. A stopped Server boots with the change at its next start; a running one keeps the images it started with until its next restart. Changing the list no longer replaces the Server. Detaching goes first, so a swap of the two slots works. The attribute is still not read back (`install_media` shows what is attached now).
- Requires `github.com/phron-net/api` v0.38.0.

## 0.22.0

- `phron_custom_operating_system` takes `url` as a source (`https_url`, and an optional `sha256`): Phron downloads a raw or qcow2 disk image, or for `kind = "install_media"` an ISO, from an https URL, with the same limits as an object in a bucket. The import fails when the file's SHA-256 differs from `sha256`. A query string in `https_url` (a signed URL's token) is used for the download and never read back, so the state keeps the address you wrote. A host that has only an IPv4 address is reached through a public gateway and can be slow. `url` is one of the exclusive sources and replaces the resource when it changes; the `phron_custom_operating_system` and `phron_custom_operating_systems` data sources answer it (without the query string).
- Requires `github.com/phron-net/api` v0.36.0.

## 0.21.0

- Install media. `phron_custom_operating_system` takes `kind` (`"disk"`, the default, or `"install_media"`: an ISO of at most 20 GiB from `bucket_object`, or a copy of another installer image), `firmware` (`"bios"`, `"uefi"` or `"uefi_secure"`) and `tpm` (a virtual TPM 2.0), all read back. `firmware` and `tpm` change in place and do not affect Servers already created; `kind` replaces the resource. A copy takes its source's `firmware` and `tpm`.
- `phron_server` takes `install_media_ids` (one or two installer images; the Server gets an empty disk and boots the first one, has no cloud-init, so `ssh_key_ids` may be empty and `user_data` is refused), `firmware` and `tpm` (only with `custom_operating_system_id` or `install_media_ids`), and answers `install_media`, the ids of the images attached now. All three arguments are fixed at creation: changing one replaces the Server. The API attaches and detaches installer images only on a stopped Server, which this provider does not do, so `install_media_ids` is not read back and there is no attach resource: detach an image after the install in the console or through the API.
- The `phron_custom_operating_system` and `phron_custom_operating_systems` data sources answer `kind`, `firmware` and `tpm`, and take `kind` to find installer images (without it they list disks only).
- Requires `github.com/phron-net/api` v0.35.0.

## 0.20.0

- Dedicated storage is bought in blocks, and its fee includes no storage. `phron_dedicated_storage` takes `block` (required: the key of the block to buy first) and `block_count` (optional, default 1: how many of it), and answers `reserved_bytes` (the usable bytes of every block bought, billed at the storage rate whether they are filled or not) and `blocks` (how many blocks were bought in all). A dedicated storage never grows by itself. **A configuration that creates a `phron_dedicated_storage` must now set `block`.** `block` and `block_count` are read only at the create, like `accepted_monthly_fee`: a later change updates the state and neither buys a block nor replaces the storage. An existing storage takes them into the state on the next apply (the API does not return them), without any call.
- New resource `phron_dedicated_storage_blocks`: buys more blocks for an existing dedicated storage (`dedicated_storage_id`, `block`, `block_count`, optional `workspace_id`). All or nothing, and the apply waits until the added space is usable (after 15 minutes, or if the wait fails, it only warns and keeps the purchase, since an error would taint the resource and a replacement would buy the blocks again). The purchase happens once, at the create. The API has no call that returns a block, so destroying the resource only removes the purchase from the state, and the apply warns that the blocks stay with the storage and are billed until the storage is deleted. To buy again, add another resource.
- New data source `phron_dedicated_storage_availability`: the blocks that can be bought in a Location now (`blocks`: `key`, `usable_bytes`, `available`, largest first), with `available`, `unavailable_reason` and `max_bytes`.
- `phron_dedicated_storage_quote`: `monthly_fee` includes no storage, `price_per_gb_hour` is the rate on the reserved bytes, and `available` means a block can be bought in the Location now. `included_bytes` is still answered (0 when the price includes none).
- Requires `github.com/phron-net/api` v0.32.0 (v0.31.0 added the blocks; `block_count` on the create is new in v0.32.0).

## 0.19.0

- The `phron_storage_overview` data source reads this month's data sent from Object Storage: `egress_internet_bytes_this_month` (bytes to the internet as billing counts them, before the free first tier; until Phron splits the internet from Phron Servers it also counts data sent to Phron Servers), `egress_phron_bytes_this_month` (bytes to Phron Servers, not charged; 0 until that split) and `egress_internet_free_gb` (the decimal GB each UTC calendar month includes at no charge; `price_per_tb_egress_internet` applies above it). Both byte figures are null when the API could not read this month's figure from billing, never 0.
- Requires `github.com/phron-net/api` v0.29.0.

## 0.18.0

- `phron_server` no longer has `uplink_pending`: the API no longer records a 10 Gbps wish, so there is nothing to read. Remove any reference to it.
- With no 10 Gbit room, `uplink = "10gbps"` no longer fails the apply. A create or a resize that asks for it is applied on `"1gbps"` (the rest of the create or resize still applies), `uplink` keeps `"10gbps"` in the state, and the apply warns: setting up 10 Gbps usually takes 1-2 business days and the Server runs on 1 Gbps until then. Run `terraform apply` again after that. A refresh reads the tier the Server really holds, so the next plan shows the change again and the next apply retries the resize.
- A resize refused with RESOURCE_EXHAUSTED (the room went between the check and the resize) is still an error.
- Requires `github.com/phron-net/api` v0.27.0 (the API removed the 10 Gbps wish fields of `Server`).

## 0.17.0

- `phron_server` changes `uplink` through the API's ResizeServer, in the same call as a size change, because the API no longer has a call for the uplink alone. `"10gbps"` moves the Server to a host with a 10 Gbit link in its series and Location, or leaves it where it is when its host has one; `"1gbps"` leaves it where it is.
- With no 10 Gbit room, `"10gbps"` is refused as a whole and the API records the wish: the apply fails with "No 10 Gbps room in this Location now", the Server stays on 1 Gbps, `uplink` reads `"10gbps"` and `uplink_pending` is `true`, so the next plan has no change. You are emailed once a host has room; then choose 10 Gbps on the Server's Resize card. This replaces the 0.16.0 note that the 10 Gbps link is added within about 1 business day.
- A create with `"10gbps"` and no room is still created on `"1gbps"`, with the same wish recorded.
- An update that fails part way saves the steps that went through in the state, not the configuration.
- New resource `phron_dedicated_storage`: dedicated Object Storage, storage of the Organization's own in one Location with its own S3 endpoint and bucket names, at a monthly fee billed by the hour. It takes `name`, `location`, optional `workspace_id`, and `accepted_monthly_fee` and `accepted_currency`, the price you accept: the create fails when the price in force differs. The apply waits until the storage is active. Destroying it deletes every bucket and object in it and waits until the storage is gone (its name stays taken until then). An Organization may have 5 unless Phron changed its limit. Import by id, or `<workspace id>/<id>`.
- New data source `phron_dedicated_storage_quote`: the monthly and hourly fee, the included stored bytes, the price above them, whether a Location can take one now, and the Organization's limit and count.
- `phron_storage_bucket`, `phron_storage_bucket_limit`, `phron_storage_key` and the `phron_storage_overview` data source take `dedicated_storage_id`: set, they act on that dedicated storage; unset, on shared storage as before. A bucket in a dedicated storage imports as `<dedicated storage id>/<full name>`.
- Requires `github.com/phron-net/api` v0.26.0 (`ChangeServerUplink` is removed from the API; dedicated storage is added).

## 0.16.0

- `phron_server` takes `uplink`, `"1gbps"` (the default) or `"10gbps"`: the network uplink of the Server. The 10 Gbps uplink is shared with other Servers and has a fee on top of the price, which the price list gives (`uplink_hourly_price` of `phron_server_quote`); it includes 4 TB of outbound traffic a month, the 1 Gbps uplink 1 TB. Changing it on an existing Server is an in-place update, and moving to `10gbps` may restart the Server once.
- `phron_server` takes `scheduled_disk_backups` (bool, default `false`): a daily disk backup of the Server, billed hourly per GiB of its disk while the Server is enrolled. A new Server is not enrolled; `true` turns the backups on and `false` turns them off, in place. The provider reads the setting back from the API.
- `phron_server_quote` takes `uplink` (the uplink quoted) and answers `uplink_hourly_price` (the uplink's part of `hourly_price`) and `uplink_10g_available`.
- `phron_server` answers `uplink_pending` (bool): `true` while a `10gbps` uplink you asked for is recorded but not installed yet. When no host with a 10 Gbit link has room, the Server starts on 1 Gbps at the 1 Gbps price and the 10 Gbps link is added within about 1 business day; `uplink` reads `"10gbps"` in that time, so the plan stays stable.
- Requires `github.com/phron-net/api` v0.24.0.

## 0.15.1

- Wording only: the `own_prefix` documentation now says what the apply prints (`invalid_argument` with the API's own /64 sentence) and no longer a problem name the error does not carry; the series-change refusal says "the nearest it sells" for the memory and disk it names.
- Requires `github.com/phron-net/api` v0.22.0.

## 0.15.0

- `phron_server_quote`: the price attributes are renamed, because they hold the amount in the quote's `currency` and not always US dollars: `hourly_usd` is now `hourly_price`, `own_prefix_hourly_usd` is now `own_prefix_hourly_price` and `scheduled_disk_backup_hourly_usd` is now `scheduled_disk_backup_hourly_price`. The values are unchanged. Update every reference to the old names (for example `data.phron_server_quote.x.hourly_usd`).
- Requires `github.com/phron-net/api` v0.22.0.

## 0.14.0

- Changing `series_code` of a `phron_server` now quotes the move first and sends the configured `vcpus`, `memory_gib` and `disk_gib` with it. Each series sells its own memory figures and disk sizes, so the exact size of a Server seldom fits another series. When the configured size is not what the new series sells for those vCPUs, the apply fails before anything changes and says which `memory_gib` and `disk_gib` to set (the disk never shrinks); a series that cannot sell the Server at all, for example because it has more vCPUs than the series sells or needs Dedicated vCPUs the series lacks, fails with the series' own reason instead of "no room". Earlier releases sent the size only when it had changed and left the rest to the API.
- Requires `github.com/phron-net/api` v0.21.0.

## 0.13.0

- A size below the Server series' threshold has no own /64, and a Server's own /64 is now removed by a resize or series change to such a size unless the configuration says otherwise. With `own_prefix = false` (or left out) the resize or series change removes a bought /64: the Server gets a /120 block and **a new IPv6 address (`ipv6_prefix`, `ssh_address`)**. With `own_prefix = true` the provider sends it on every resize, so a size below the threshold **fails the apply** with the API's `own_prefix` problem (`invalid_argument`) before anything changes, and a series change that would remove the /64 is refused before the move. Earlier releases kept a bought /64 below the threshold. Set `own_prefix = false` to give the /64 up deliberately.
- Requires `github.com/phron-net/api` v0.20.0.

## 0.12.0

- A Server's memory is no longer free: each series sells one memory figure per tier and vCPU count. `memory_gib` of `phron_server` and `phron_server_quote` must be one of those figures (the console's create page and the pricing listing show them); the smallest Shared Server, 2 vCPUs, has 2 GiB on every series, so `vcpus = 2, memory_gib = 4` is now refused. The examples use 2 GiB.
- Requires `github.com/phron-net/api` v0.19.0.

## 0.11.0

- `phron_server` takes `own_prefix` (bool, default `false`): buy the Server its own IPv6 /64, billed hourly, instead of the free /120 block of addresses every Server has otherwise. Only sizes from the Server series' threshold on may buy one. Changing it on an existing Server is an in-place update (a resize) that **changes the Server's IPv6 address (`ipv6_prefix`, `ssh_address`) and restarts a running Server**; a Server that bought a /64 keeps it when a later resize takes it below the threshold. The provider reports `ipv6_prefix` and `ssh_address` as changing in the plan.
- `phron_server_quote`: `own_prefix` is now an argument (quote the Server with its own /64 bought) instead of a read-only answer, and there are two new answers, `own_prefix_eligible` and `own_prefix_hourly_usd` (the /64's part of `hourly_usd`). Remove any read of the old `own_prefix` answer.
- Requires `github.com/phron-net/api` v0.18.0.

## 0.10.0

**Upgrade the provider and rename the settings below before your next `terraform apply`.** An earlier release does not understand the API's new field names: it reads a Custom Operating System made with the `snapshot` source as having none and plans to replace it, which deletes the Custom Operating System and then fails to create it again (the deletion cannot be undone), and the API refuses its `restore_from_backup_id`. Do not apply with `-auto-approve` until you have upgraded.

Breaking, following the API's new names for the copies of a Server's disk: a scheduled disk backup (taken daily) and an on-demand disk backup (previously "Snapshot"). There are no aliases.

- `phron_server`: `restore_from_backup_id` is now `restore_from_disk_backup_id`.
- `phron_custom_operating_system` (resource and data sources): the `snapshot` source block is now `disk_backup`, and its `snapshot_id` is now `disk_backup_id`.
- `phron_server_quote`: `backup_hourly_usd` is now `scheduled_disk_backup_hourly_usd`.
- Requires `github.com/phron-net/api` v0.15.0.

## 0.9.0

- Breaking: `phron_storage_overview` no longer has `monthly_minimum`. Object Storage has no monthly minimum charge, so the attribute was always empty. Remove any reference to it.
- Requires `github.com/phron-net/api` v0.14.0.

## 0.8.0

- `phron_storage_overview` returns `price_per_tb_egress_internet`, the price per TB (1,000,000,000,000 bytes) of data sent from Object Storage to the internet, in `pricing_currency`. Data sent to a Phron Server is not charged.

## 0.7.0

- vCPU prices depend on the Server series. A `phron_server` or `phron_server_quote` that names no `series_code` now means the standard series, `I-SPR`.
- Requires `github.com/phron-net/api` v0.12.0.

## 0.6.0

- `phron_storage_overview` returns `price_per_gb_hour`, the storage price per GB (1,000,000,000 bytes) per hour in `pricing_currency`, to two significant figures. `price_per_gb_month_usd` stays for existing configurations.
- Requires `github.com/phron-net/api` v0.8.0.

## 0.5.0

- `phron_storage_key` takes `folders` (a bucket and a folder ending in `/`): a key limited to those folders instead of whole buckets. An empty set is refused, and a key the API answers without those folders is deleted and the apply fails.
- `phron_storage_key` refuses `bucket_names = []`, which asked for a key reaching every bucket. Omit `bucket_names` for that.
- Requires `github.com/phron-net/api` v0.7.0.

## 0.4.0

- `phron_storage_key` creates a Workspace Key (the API now requires every key to name its owner) and returns `owner_kind`.
- Requires `github.com/phron-net/api` v0.6.0.

## 0.3.2

- `phron_custom_operating_system`: a copy (`source_custom_operating_system_id`) takes `cloud_init` and `login_user` from its source, so both are now computed when unset and no longer produce an "inconsistent result after apply"; the values the API returns are stored for every source.

## 0.3.1

- `phron_ssh_key`: a whitespace-only difference in `public_key` (a trailing newline from `file()`) is no longer a replacement; an imported key used to plan a replace of the key and every Server using it.

## 0.3.0

- `phron_server` takes `series_code` (optional, computed): the Server series it is created in; changing it moves the Server to another series in place (`ChangeServerSeries`, with a restart).
- `phron_server_quote` takes `series_code` and `workspace_id`, and returns `currency`, the ISO 4217 code of the prices (the currency of the Wallet that pays for the Workspace). `hourly_usd` and `backup_hourly_usd` keep their names and now hold the amount in that currency.
- `phron_storage_overview` returns `pricing_currency` and `monthly_minimum`, `price_per_million_write_requests` and `price_per_million_read_requests`; `price_per_gb_month_usd` holds the amount in `pricing_currency`.
- Requires `github.com/phron-net/api` v0.5.0.

## 0.2.0

- Resource `phron_custom_operating_system` (a bootable disk from a Snapshot, a bucket object or another Custom Operating System; create waits until it is ready, `timeouts.create` defaults to 30m) and data sources `phron_custom_operating_system` and `phron_custom_operating_systems`.
- `phron_server` takes `custom_operating_system_id` as an alternative to `operating_system_id` (exactly one of the two); `operating_system_id` is now optional.
- Resource `phron_private_network` (a layer 2 network between Servers of one Workspace and Location, free; create waits until it is ready, delete waits until it is gone, a rename is in place, location, range and IPv6 replace it).
- `phron_server` takes `private_network_ids`, attached at creation. The API attaches and detaches only a stopped Server, so changing the set replaces the Server.
- Requires `github.com/phron-net/api` v0.3.0.

## 0.1.0

First release.

- Resources: `phron_server`, `phron_ssh_key`, `phron_storage_bucket`, `phron_storage_bucket_limit`, `phron_storage_key`.
- Data sources: `phron_locations`, `phron_operating_systems`, `phron_server_quote`, `phron_storage_overview`.
- Import: `phron_server`, `phron_ssh_key` (by id) and `phron_storage_bucket` (by full name).
- Releases are signed (see the README for the key and the verification commands).
