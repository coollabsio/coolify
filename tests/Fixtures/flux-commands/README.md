# Flux command recordings

These files contain the requests that the PHP code of Coolify sends to the internal API of Flux. Use them to check that the Go code sends the same requests. The files are plain JSON. You do not need PHP to read them.

`tests/Support/FluxCommandRecorder.php` writes the files while the existing tests run. Do not edit the JSON files by hand.

## Format

There is one JSON file for each test file. For example, `Feature/NodeLogsTest.json` is for `tests/Feature/NodeLogsTest.php`.

| Field | Content |
| --- | --- |
| `source` | The test file |
| `recordings[].tests` | The names of the tests that send this sequence of requests. Tests with an equal sequence share one entry |
| `recordings[].requests` | The requests of one test. The position in the list is the sequence number |
| `requests[].method`, `requests[].path` | The HTTP method and the path, without the host |
| `requests[].body` | The JSON body. `null` shows that the request had no body |

- `{}` and `[]` are different. Each one is as PHP sent it.
- The keys are in the order that PHP sent.
- The files do not contain headers. PHP sends `Authorization: Bearer <token>` and `Accept: application/json` with each request.
- PHP writes `/` as `\/` in the body. The files show `/`. The two forms have the same meaning in JSON.
- A test that sends no request to Flux is not in the files.
- The files do not contain the database state that causes a request. Read the test to find it.

## Placeholders

Some values change in each run. The recorder replaces them with a placeholder, for example `<id:1>`. In one test, equal values have the same placeholder. The number shows the order of the first occurrence. The numbers start again at 1 for each test. A placeholder can be a part of a string, for example `coolify-<id:3>-main`.

| Placeholder | Value |
| --- | --- |
| `<id:n>` | A public ID: 24 lowercase letters and digits |
| `<uuid:n>` | A UUID |
| `<ip:n>` | A random public IPv4 address of a Node |
| `<cidr:n>` | A random CIDR of a cluster |
| `<image:n>` | A random image name |
| `<name:n>` | A random name of an application, a project, or an environment |
| `<random:n>` | A random string, for example a generated password |
| `<secret:n>` | A transfer secret: 64 hexadecimal digits |
| `<pem:n>` | One PEM block |
| `<unix_ms:n>`, `<unix_seconds:n>` | A time near the time of the run. The original value is a JSON number, not a string |

All other values are fixed in the tests or in the PHP code.

## Regenerate the files

Run these commands on the host, not in the dev container:

```bash
rm -r tests/Fixtures/flux-commands/Feature
RECORD_FLUX_COMMANDS=1 vendor/bin/pest --compact $(grep -rlE 'v1/commands|flux\.internal' tests/Feature)
git diff tests/Fixtures/flux-commands
```

- Run full test files. A run with `--filter` writes only the selected tests and removes the other tests from the file.
- Do the run two times. If the two results are different, a new value changes in each run. Add it to `CHANGING_VALUES` in the recorder.
- When the recordings change, update the table below. This command shows the numbers:

```bash
find tests/Fixtures/flux-commands -name '*.json' -exec cat {} + | jq -rs '[.[].recordings[] | (.tests | length) as $tests | .requests[] | {key: "\(.method) \(.path)", $tests}] | group_by(.key)[] | "\(map(.tests) | add) \(.[0].key)"'
```

## Coverage

The table shows all requests that the PHP code can send. The number is the number of requests in all tests. **GAP** shows that there is no recording.

| Request | PHP class | Recordings |
| --- | --- | --- |
| `POST /v1/commands/builder.reconcile` | `ReconcileNodeClusterNetwork` | **GAP** |
| `POST /v1/commands/container.list` | `FetchContainers`, `RunImageBuild` | 183 |
| `POST /v1/commands/container.logs` | `FetchContainerLogs`, `RunImageBuild` | 10 |
| `POST /v1/commands/database.dump` | `DumpNodeDatabase`, `BackupNodeVolume` | **GAP** |
| `POST /v1/commands/database.import` | `ImportNodeDatabase` | **GAP** |
| `POST /v1/commands/database.import.inspect` | `ImportNodeDatabase` | **GAP** |
| `POST /v1/commands/database.restore` | `RestoreNodeDatabase` | **GAP** |
| `POST /v1/commands/discovery.corrosion.inspect` | `ReconcileNodeClusterNetwork`, `InspectNodeClusterDrift` | 88 |
| `POST /v1/commands/discovery.corrosion.reconcile` | `ReconcileNodeClusterNetwork` | 41 |
| `POST /v1/commands/image.build` | `RunImageBuild` | **GAP** |
| `POST /v1/commands/image.fetch` | `FetchNodeImage` | **GAP** |
| `POST /v1/commands/image.load` | `RunImageBuild` | **GAP** |
| `POST /v1/commands/image.prune` | `CleanupNodeImages` | **GAP** |
| `POST /v1/commands/image.serve` | `FetchNodeImage` | **GAP** |
| `POST /v1/commands/ingress.certificate.import` | `ClusterMoveCertificates` | **GAP** |
| `POST /v1/commands/ingress.reconcile` | `ReconcileNodeClusterNetwork` | 39 |
| `POST /v1/commands/logs.read` | `FetchNodeLogs` | 8 |
| `POST /v1/commands/network.cluster.leave` | `LeaveNodeClusterNetwork` | 15 |
| `POST /v1/commands/network.firewall.inspect` | `InspectNodeClusterDrift` | 9 |
| `POST /v1/commands/network.firewall.reconcile` | `ReconcileNodeClusterNetwork` | 42 |
| `POST /v1/commands/network.wireguard.inspect` | `InspectNodeClusterDrift`, `FailOverNode` | 11 |
| `POST /v1/commands/network.wireguard.key.ensure` | `ReconcileNodeClusterNetwork` | 5 |
| `POST /v1/commands/network.wireguard.reconcile` | `ReconcileNodeClusterNetwork` | 47 |
| `POST /v1/commands/system.info` | `FetchFluxNodeInformation` | 5 |
| `POST /v1/commands/system.ping` | `PingFluxConnection` | 1 |
| `POST /v1/commands/trust.bundle.update` | `DistributeFluxTrustBundle` | 3 |
| `POST /v1/commands/volume.backup` | `BackupNodeVolume` | **GAP** |
| `POST /v1/commands/volume.delete` | `DeleteNodeVolumes` | 3 |
| `POST /v1/commands/volume.import` | `ClusterMoveDataCopier` | **GAP** |
| `POST /v1/commands/volume.receive` | `ReceiveNodeVolumes` | 3 |
| `POST /v1/commands/volume.serve` | `ServeNodeVolumes` | 2 |
| `POST /v1/commands/workload.deploy` | `DispatchWorkloadDeployment` | 31 |
| `POST /v1/commands/workload.exec` | `RunNodeWorkloadCommand` | **GAP** |
| `POST /v1/commands/workload.lifecycle` | `DispatchWorkloadLifecycle`, `RunImageBuild`, `CancelNodeBuild` | 45 |
| `POST /v1/commands/workload.reconcile` | `SyncNodeWorkloadSet` | **GAP** |
| `POST /v1/servers/revoke` | `RevokeFluxCredentials` | 6 |
| `POST /v1/terminals` | `OpenNodeWorkloadTerminal` | **GAP** |
| `POST /v1/transfers` | `ImportNodeDatabase`, `ClusterMoveDataCopier` | **GAP** |
| `DELETE /v1/transfers/{transfer_id}` | `ImportNodeDatabase`, `ClusterMoveDataCopier` | **GAP** |

### Gaps

These gaps have an existing test setup that a new test can use:

| Request | Setup to extend |
| --- | --- |
| `builder.reconcile` | `NodeClusterNetworkTest`: give the Node the `builder.reconcile.v1` capability, and add the reply to the fake |
| `workload.reconcile` | `NodeWorkloadLifecycleTest`: give the Node the `workload.reconcile.v1` capability, and run `SyncNodeWorkloadSet` |
| `workload.exec` | `NodeWorkloadLifecycleTest`: run `RunNodeWorkloadCommand` with a reply that has the state `succeeded` |
| `image.prune` | `NodeWorkloadLifecycleTest`: run `CleanupNodeImages` with a queued operation |
| `POST /v1/terminals` | `ClusterApplicationParityTest`: open a terminal, in the same way as the container log tests |
| `POST /v1/transfers`, `DELETE /v1/transfers/{transfer_id}` | `RestoreNodeDatabaseStartCommandTest`: call `ImportNodeDatabase::registerTransfer()` and `deleteTransfer()` |
| `database.import.inspect` | `RestoreNodeDatabaseStartCommandTest`: read a file of the server as a team owner |
| `database.restore` | `RestoreNodeDatabaseStartCommandTest`: add an S3 storage and a backup execution. The signed URL needs a new placeholder |

The other gaps have no test setup that is easy to extend: `database.dump`, `database.import`, `image.build`, `image.fetch`, `image.load`, `image.serve`, `ingress.certificate.import`, `volume.backup` and `volume.import`.

Some requests have recordings, but not with these optional fields:

- `workload.deploy`: `secrets`, `container_socket_paths`, `user`, `user_labels`, `cdi_devices`, `registry_username`, `registry_password`, and the runtime options.
- `network.firewall.reconcile`: `outbound_blocked_ips` and `published_ports`.
- `ingress.reconcile`: `trusted_forward_ips`, all HTTPS fields (`tls_*`, `acme_*`, `ingress_public_ips`), and the newer route fields (for example `path`, `redirect_host`, `http_only`, `noindex`, `strip_path`).
