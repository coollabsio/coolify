---
type: fixed
version: 4.8.0-rc.2
---
No way to see the runs of a storage backup through the API or MCP, so an agent could not check that a volume backup ran ([#12925](https://github.com/coollabsio/coolify/issues/12925))

- `GET /api/v1/{applications,databases,services}/{uuid}/storages/{storage_uuid}/backups/executions` and the MCP tool `list_backup_executions` with `resource`, `uuid`, and `storage_uuid` list the runs. The run endpoint and `manage_storage` `run_backup` return the `execution_uuid` of the queued run
