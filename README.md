# terraform-provider-phron

Terraform provider for [Phron](https://phron.net): Servers and Object Storage, managed through the public Phron API ([phron-net/api](https://github.com/phron-net/api)).

```hcl
terraform {
  required_providers {
    phron = {
      source = "registry.opentofu.org/phron-net/phron"
    }
  }
}

provider "phron" {} # credentials from the environment, see below
```

**Status: early release (0.x).** The provider builds and passes its unit tests in CI, and has been run against the live API: Servers (create, in-place resize, import, destroy; cloud-init `user_data`), SSH keys, buckets (create, import, destroy), bucket limits and Storage Access Keys (a key was used against the S3 endpoint), the four data sources, and the refused-login and missing-permission error paths. Run live 2026-11-29 with v0.3.0: Private Networks (a Server attached at creation boots with the second interface), `series_code` (read back with it unset, then changed in place: the guest's processor and boot id changed), `phron_server_quote.currency`, `phron_storage_overview.pricing_currency`, Custom Operating Systems (a copy of a Packer-built image, and a Server created from it), and import of a Server, an SSH key and a Private Network. Run live 2026-12-07 with v0.25.0: Shared File Systems and Mounts (create priced by the quote, attach to a stopped Server, resize, a stale price refused, a destroy that waits for unexported files or discards them, and a create that waits for a Shared File System being deleted). Run live 2026-12-16 with v0.35.0 (the released zip, verified against its signed checksums, in a development override; OpenTofu 1.13.11): two Workspaces, one with an `external_ref` and `max_servers = 1`, and a Debian 13 Server in one of them; a plan after the apply changed nothing; a Workspace made with the `phron` command line was imported into a new configuration and planned with no change; `tofu destroy` removed the Server before its Workspace; the `phron_workspace` data source found a Workspace by id and by `external_ref`, and refused a reference that matched none. Run live 2026-12-14 with v0.30.0 from the OpenTofu Registry (OpenTofu 1.13.11): `uplink = "10gbps"` with no 10 Gbit host free in the Location, so the Server came up on 1gbps with the warning "10 Gbps not set up yet" and the next plan showed the uplink change again; `phron_storage_overview` read `egress_internet_bytes_this_month` 268436266 after four 64 MiB downloads, and `egress_phron_bytes_this_month` 0. Run live 2026-12-05 with OpenTofu 1.13.11: dedicated storage (`phron_dedicated_storage` from the `phron_dedicated_storage_quote` price, then a bucket and a key with `dedicated_storage_id` and the `phron_storage_overview` data source; the key wrote and read an object at the storage's own S3 endpoint; a second plan changed no resource; destroy waited until the storage was gone, 1 min 24 s). Not yet run live: Object Lock buckets, `limit_bytes` on the bucket resource, `restore_from_disk_backup_id`, Dedicated-tier Servers, Ubuntu and AlmaLinux images, a Server in a Workspace of a second Location, and the `TestAcc*` acceptance tests. A bucket limit and a Storage Access Key cannot be imported. It is listed on the OpenTofu Registry as `phron-net/phron`, so `tofu init` can download it (index read 2026-12-07: v0.1.0 to v0.26.0; there is no v0.20.0, its changes shipped in v0.21.0). Run live 2026-12-16 with v0.36.0 (the released zip, verified against its signed checksums, in a development override; OpenTofu 1.13.11): one Workspace with `max_servers = 1` and a Debian 13 Server in it, running; a second Server in the configuration was refused with "This Workspace allows 1 Server."; `suspended = true` stopped the Server answering ping6 within seconds, a second Server then was refused with "This Workspace is suspended.", a plan after the apply changed nothing, and `suspended = false` brought ping6 back within seconds; `data.phron_workspace_costs` read the month through every page (`month_complete` false); `tofu destroy` removed the Server before its Workspace. It is not published to the HashiCorp Terraform Registry, so with Terraform the `source` needs the full address `registry.opentofu.org/phron-net/phron`, as above; OpenTofu takes it with or without the host (both read 2026-12-27 with v0.48.0).

## Credentials

The provider signs in as an **API client**: an OAuth client-credentials machine user of your Organization or individual account, created on the console's API clients page (an Organization Admin, or you with an individual account, makes one, picks its Role and sees the client ID and secret once). The Role of the API client decides what the provider may do; a Viewer cannot create or delete anything, and a Developer can manage Servers, SSH keys, buckets and its own keys but cannot delete a bucket (`terraform destroy` of a bucket needs the Admin Role).

A client of an individual account works in one Workspace with a Workspace Role (Workspace Admin, Developer or Viewer): a resource or data source that leaves out `workspace_id` uses that Workspace. It cannot create a Workspace, read the costs of every Workspace, or buy a Server commitment (so it cannot create or change a Lite Server).

| Attribute | Environment variable | Default |
|---|---|---|
| `client_id` | `PHRON_CLIENT_ID` | none (required) |
| `client_secret` (sensitive) | `PHRON_CLIENT_SECRET` | none (required) |
| `endpoint` | `PHRON_ENDPOINT` | `https://api.phron.net` |
| `token_url` | `PHRON_TOKEN_URL` | `https://api.phron.net/oauth/token` |

```sh
export PHRON_CLIENT_ID=...
export PHRON_CLIENT_SECRET=...
terraform init && terraform apply
```

## Resources and data sources

| Name | Purpose |
|---|---|
| `phron_server` | A Server. Create waits until it is running; a size change resizes it in place; destroy deletes it and its disk for good; its on-demand disk backups stay restorable for seven days, a scheduled one until seven days after it was taken, a "Before restore" copy until it expires (a used-up balance deletes them at once, except one that is the only copy of the disk). |
| `phron_custom_operating_system` | A bootable disk saved from an on-demand disk backup, a bucket object or another Custom Operating System. Create waits until it is ready; a Server can be created from it (`custom_operating_system_id`). Billed by stored GiB while it exists. |
| `phron_ssh_key` | A saved SSH public key that Servers install at first boot. |
| `phron_server_disk` | An extra blank hard disk of a stopped A-MTS Server (no other series), billed per GiB per hour; no backup covers it. `phron_server.extra_disk_gib` makes disks with a new Server. Import as `<server id>/<disk id>`. |
| `phron_ipv4_address` | A public IPv4 address held by a Workspace in one Location, billed for every hour it is held. Attach it to a Server with `server_id` (in place; detach by removing it), set its reverse DNS name, destroy it to delete it for good. `phron_server.new_ipv4_addresses` buys addresses with the Server. |
| `phron_workspace` | A Workspace: the unit that holds billable resources and is paid by one billing account. It has a name, your own `external_ref`, optional Server and vCPU limits and a `suspended` switch (a suspended Workspace's Servers answer nothing on the network); the default Workspace cannot be deleted. |
| `phron_sandbox` | A Sandbox: an isolated Linux environment started from a Sandbox Template in a Location, waited for until it is running. Its timeouts change in place; its template, template version, Location, Workspace and size (vCPUs, memory and disk) replace it when changed. |
| `phron_sandbox_template` | A Sandbox Template: the OCI image or Dockerfile Sandboxes start from, with their class, size (vCPUs, memory and disk) and idle timeout. Creating it waits until its first version is published; changing `image` or `dockerfile` publishes a new version in place. |
| `phron_storage_bucket` | An S3-compatible bucket, optionally with Object Lock and a size limit. |
| `phron_storage_bucket_limit` | The size limit of an existing bucket (use instead of `limit_bytes` on the bucket, not together). |
| `phron_storage_replication_rule` | One bucket copied into another, in another location or the same one. |
| `phron_storage_location_replication` | Every bucket of a location, those made later included, copied to another. |
| `phron_storage_key` | A Storage Access Key. |
| `phron_dedicated_storage` | Dedicated Object Storage: the Organization's own storage in one Location, with its own endpoint. Bought in blocks: a monthly fee with no storage in it, and the reserved bytes of the blocks billed whether they are filled or not. |
| `phron_dedicated_storage_blocks` | A purchase of more blocks for an existing dedicated storage (it never grows by itself). A bought block cannot be returned: destroying the resource only forgets the purchase. |
| `phron_file_system` | A Shared File System: one shared file tree over an existing bucket, with a reserved cache, mounted by Servers and attached to Sandboxes. Create waits until it is active; a cache-size change resizes it in place; destroy removes the cache and keeps the bucket and its objects. |
| `phron_file_system_mount` | A Shared File System attached to a stopped Server at a path (`/mnt/<name>` by default). Destroying it takes the Server off the Shared File System's network. |
| `data.phron_custom_operating_system` | One Custom Operating System, by id or name. |
| `data.phron_custom_operating_systems` | The Custom Operating Systems of the Organization. |
| `data.phron_locations` | Locations a Server can live in. |
| `data.phron_operating_systems` | Operating Systems a Server can be created from. |
| `data.phron_server_quote` | Prices and checks a Server size. |
| `data.phron_workspace` | One Workspace, by its id or by its `external_ref`. |
| `data.phron_workspace_costs` | What every Workspace of the Organization cost in one month, read through every page, with the totals and whether the month is complete. |
| `data.phron_workspace_cost` | What one Workspace cost per day and Service in a date range. |
| `data.phron_storage_overview` | State, endpoint, usage and price of a Workspace's Object Storage. |
| `data.phron_dedicated_storage_quote` | Monthly fee, the price per reserved GB and hour, and whether a block can be bought in a Location. |
| `data.phron_dedicated_storage_availability` | The blocks of dedicated storage that can be bought in a Location now. |
| `data.phron_file_system_quote` | The hourly price of a Shared File System's cache at a size, and whether it can be created or resized now. Pass its `hourly_price` as `accepted_hourly_price`. |

Full descriptions of every attribute: [docs/](docs/) (generated by tfplugindocs; the `docs` workflow fails when they drift from the schema). Examples: [examples/server](examples/server) and [examples/bucket](examples/bucket).

## Secrets live in the state

`phron_storage_key.secret_access_key` is returned by the API once, at creation, so Terraform keeps it in the state file (marked sensitive, but stored in plain text). `phron_server.user_data` is kept from your configuration (the API never returns it) and is also marked sensitive. Store the state in a backend that encrypts it and restricts who can read it, and do not put secrets in `user_data`: anyone who can read the guest's disk can read it.

## Behaviour notes

- A Server, SSH key, bucket or key that was deleted outside Terraform is removed from the state on the next refresh (the API answers `NOT_FOUND`).
- Creating a Server is idempotent: the provider makes one request id per create and reuses it on its own retries, so a retry cannot create a second Server. Calls the API answers with `UNAVAILABLE` (including a gateway rate limit) are retried a few times.
- A Workspace's `suspended` switch cuts its Servers off the network until it is set back to false (their disks and addresses are kept). A Server that its Workspace refuses (the Server cap, or a suspended Workspace) fails its create or resize with the API's sentence, unchanged.
- The first bucket of a Workspace also creates its storage. That needs a positive balance and can take minutes; the provider waits.
- Destroying a bucket needs it to be empty.
- API clients are not managed by this provider: there is no `phron_api_client` resource or data source yet, because the API serves client creation only to the console. Make an API client on the console's API clients page and pass its ID and secret as `PHRON_CLIENT_ID` and `PHRON_CLIENT_SECRET`. The secret is shown once, so there is nothing to import.

## Development

Regenerate the docs with tfplugindocs v0.25.0 (`generate --provider-name phron`); the `docs` workflow prints the regenerated files in its log when they differ from the committed ones. Unit tests run against an in-process fake of the API (`testAPI` in `internal/provider/testutil_test.go`); the plan/apply tests (`unitTest`, `internal/provider/plan_apply_test.go`) give the provider that fake's clients and run Terraform plans and applies against it, so Terraform's own checks (an apply's result matches its plan, the plan after it is empty) run in CI. CI installs Terraform for them. Acceptance tests (`TestAcc*`) create real, billed objects and run only with `TF_ACC=1` and credentials in the environment; CI does not run them.

## Releases

A release is a pushed `vX.Y.Z` tag: the `release` workflow builds the provider for Linux, macOS, Windows and FreeBSD with GoReleaser, signs the `SHA256SUMS` file and publishes a GitHub release. The signing key is `Phron Provider Release <security@phron.net>`, fingerprint `4436 898F 0F73 4FE8 43A8 199E ADAF 3F40 8DB8 38BD`; its public half is [keys/phron-provider-release.asc](keys/phron-provider-release.asc). To check a download:

```sh
gpg --import keys/phron-provider-release.asc
gpg --verify terraform-provider-phron_<version>_SHA256SUMS.sig terraform-provider-phron_<version>_SHA256SUMS
sha256sum -c --ignore-missing terraform-provider-phron_<version>_SHA256SUMS
```

## License

Apache License 2.0. See [LICENSE](LICENSE).
