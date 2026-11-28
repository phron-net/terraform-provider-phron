# Changelog

## Unreleased

- Resource `phron_custom_operating_system` (a bootable disk from a Snapshot, a bucket object or another Custom Operating System; create waits until it is ready, `timeouts.create` defaults to 30m) and data sources `phron_custom_operating_system` and `phron_custom_operating_systems`.
- `phron_server` takes `custom_operating_system_id` as an alternative to `operating_system_id` (exactly one of the two); `operating_system_id` is now optional.
- Requires `github.com/phron-net/api` v0.2.0.

## 0.1.0

First release.

- Resources: `phron_server`, `phron_ssh_key`, `phron_storage_bucket`, `phron_storage_bucket_limit`, `phron_storage_key`.
- Data sources: `phron_locations`, `phron_operating_systems`, `phron_server_quote`, `phron_storage_overview`.
- Import: `phron_server`, `phron_ssh_key` (by id) and `phron_storage_bucket` (by full name).
- Releases are signed (see the README for the key and the verification commands).
