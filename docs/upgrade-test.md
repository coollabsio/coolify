# Test a self-hosted Coolify upgrade

Use `scripts/upgrade-test` from the repository root on Linux x86-64. The tool installs the current stable release in a disposable Ubuntu 24.04 VM. It runs the published [upgrade script](https://cdn.coollabs.io/coolify/upgrade.sh) inside that VM. It never mounts a host directory or the host Docker socket. It does not import a backup.

## Requirements

- Access to KVM, QEMU with user networking, qemu-img, xorriso, OpenSSH, curl, jq, flock, Python 3 and Git.
- Docker with BuildKit for a local build. Use a trusted checkout. The build uses the committed files from HEAD.
- Node.js 22 or later. Install the existing browser dependencies with `(cd e2e && npm ci && npx playwright install chromium)`.
- Two virtual CPUs and 3 GiB of guest RAM. For the journeys and the suites of `e2e/`, use `UPGRADE_TEST_CPUS=4 UPGRADE_TEST_MEMORY=6144`. Allow space for the Docker build and a sparse 32 GiB guest disk. The guest disk grows as the guest writes data. Check free space and memory if your temporary directory uses tmpfs.

The guest needs outbound internet access. QEMU forwards SSH and the Coolify web port to dynamically allocated loopback ports. This is a separate Docker host with network access. Use only synthetic data and trusted code. For an offline database migration test with a real backup, use `scripts/restore-backup-vm.sh` instead.

## Run the test

```bash
scripts/upgrade-test create
scripts/upgrade-test seed
scripts/upgrade-test snapshot
scripts/upgrade-test run local
```

1. **Create** downloads the Ubuntu image and checks the published SHA-256 checksum. To reuse a trusted local Ubuntu Noble cloud image, set `UBUNTU_IMAGE` to its absolute qcow2 path. Keep that file in place until you destroy the VM.
2. **Seed** creates an owner and a member with project access. It creates a project, an Nginx application, an environment variable, a Compose service with a volume, a PostgreSQL resource and a disabled backup schedule. It deploys Nginx and checks the API and Classic UI. The service and database are configuration fixtures.
3. **Snapshot** shuts down the guest, saves the seeded disk state, then boots the VM again.
4. **Run** builds or reuses the local production image tagged with the full Git SHA. It loads the image and helper into a registry on the guest loopback interface. The updater pulls them from there. The build uses the test version `4.99.0-test`. The check uses the Git revision label to identify the running build. Nothing is published externally.

### Test the Laravel Go pilot and recover the PHP image

After the seeded snapshot, use these commands in place of `run local`.

```bash
scripts/upgrade-test run mixed         # upgrade to the image with the Go services, all of them off
scripts/upgrade-test routes all        # Go serves the API, pages, webhooks, MCP, jobs and the schedule
scripts/upgrade-test journeys          # real operations, see below
scripts/upgrade-test e2e --project=api # the suites of e2e/, more arguments go to Playwright
scripts/upgrade-test report            # what PHP served while Go was on
scripts/upgrade-test restart
scripts/upgrade-test routes off        # PHP serves everything again
scripts/upgrade-test rollback          # the default PHP image from the same revision
```

- `run mixed` builds the optional `mixed` target. It checks that no Go process runs before you turn it on.
- `routes` writes the [settings of the mixed image](../backend/README.md#turn-go-on-in-the-mixed-image) to the `.env` file of the guest and recreates only the Coolify container. It accepts `all`, `off`, or a list of `api`, `web`, `webhooks` and `mcp`. All jobs and the schedule go to Go, except with `off`. The check reads the route log of Nginx, because a correct answer alone can come from PHP.
- `journeys [name...]` deploys Nginx, starts and stops a Compose service, starts a database, restores its backup after a data loss, runs a scheduled task, sends a signed GitHub push, calls an MCP tool, and changes a project. Each one checks the result on the server and deletes what it created. It needs access to `github.com`.
- `e2e` starts an SSH server in the guest for the server tests. The Classic UI is always PHP. To send the pages to Go, run `scripts/upgrade-test routes all svelte` first.
- `rollback` first turns the Go groups off, so that the worker gives its waiting jobs to Horizon. A PHP-only image cannot read them. It waits until Horizon has them, which takes up to 10 minutes when a delayed job is among them. Then it replaces the Coolify container, checks that the Go binaries are absent, and repeats the verification and the reboot. The upgraded database and volumes stay in place.

`journeys` and `e2e` also run against a PHP image, for a comparison. `bench php` and `bench go` measure the selected runtime. They run after `routes`, which also raises the API request limit. See the [results and their limits](laravel-go-benchmark.md#real-installation).

To return to the stable release, use `scripts/upgrade-test reset`, which restores the whole snapshot.

### Test the image without PHP

The `go` target of `docker/production/Dockerfile` has no PHP and no Node. See [the guide of the image](../backend/README.md#the-image-without-php). After the seeded snapshot, use these commands.

```bash
scripts/upgrade-test run go            # upgrade from the stable release, while jobs wait in Horizon
scripts/upgrade-test journeys
scripts/upgrade-test e2e --project=api
scripts/upgrade-test e2e --project=ui
scripts/upgrade-test rollback          # the PHP image from the same revision
scripts/upgrade-test forward           # the image without PHP again
```

- Before each change of the image, the journey `queue` pauses the worker and leaves jobs in the queue: the stop of a database, a Docker cleanup and, with PHP, two webhook messages, one of them delayed. The journey `queued` then checks on the server that the new image ran them.
- `run` prints the time in which `/api/health` and `/login` gave no `200`. Compare it with `run local` after a `reset`.
- Each verification fails when the container has a process or a program of PHP or Node, when a Go service does not run, or when the log has a `no php:` line. Chromium opens only the Svelte interface.
- `rollback` stops the container, gives the waiting jobs to Horizon with `coolify queue:hand-back`, and then starts the PHP image.

To test a new installation in place of an upgrade, destroy the VM and run `scripts/upgrade-test create go`. It runs `scripts/install.sh` of the checkout with the image, and registers the root user in the browser. `e2e` works after that. The other steps need the seeded data, and the seed needs PHP.

### Other targets and repeat runs

To test a published PR build, use `scripts/upgrade-test run pr-12345` with the actual PR number. This checks the image tag. A PR tag can change when the PR is updated. Both modes call the shell updater directly. They do not test the update button, release discovery or the backup that the UI starts.

## Results and cleanup

The command exits with an error on a failed check. A successful run prints the verified image. It checks container health, migration status, the running workload, team memberships, the project grant, the database password, the service volume and domain, the original API token, stored resources and deployment history. Chromium signs in and opens the project list in Classic, Svelte and Classic again. After a successful redeployment, the tool restarts the entire VM. It checks the running image, Nginx container, saved data, API and both interfaces again.

- `scripts/upgrade-test verify` repeats the checks and redeploys Nginx.
- `scripts/upgrade-test restart` repeats the VM restart and the checks that follow it.
- `scripts/upgrade-test reset` discards changes since the snapshot and verifies the stable installation. Reset before another run.
- `scripts/upgrade-test destroy` shuts down the guest and deletes its local state, including the snapshot and test credentials. Docker retains its local build cache and image.

VM files are private to the current user under `/tmp/jean/<checkout-name>/upgrade-test`. Set `COOLIFY_UPGRADE_TEST_DIR` for each command to use another directory, for example when `/tmp` is tmpfs. Set `UPGRADE_TEST_REVISION` to test another commit than HEAD. Set `UPGRADE_TEST_CPUS` and `UPGRADE_TEST_MEMORY` (MiB) for a larger VM. The directory contains generated credentials. Do not copy it to a report. Destroy the VM before moving the checkout or restarting the host.
