# Test a self-hosted Coolify upgrade

Use `scripts/upgrade-test` from the repository root on Linux x86-64. The tool installs the current stable release in a disposable Ubuntu 24.04 VM. It runs the published [upgrade script](https://cdn.coollabs.io/coolify/upgrade.sh) inside that VM. It never mounts a host directory or the host Docker socket. It does not import a backup.

## Requirements

- Access to KVM, QEMU with user networking, qemu-img, xorriso, OpenSSH, curl, jq, flock, Python 3 and Git.
- Docker with BuildKit for a local build. Use a trusted checkout. The build uses the committed files from HEAD.
- Node.js 22 or later. Install the existing browser dependencies with `(cd e2e && npm ci && npx playwright install chromium)`.
- Two virtual CPUs and 3 GiB of guest RAM. Allow space for the Docker build and a sparse 32 GiB guest disk. The guest disk grows as the guest writes data. Check free space and memory if your temporary directory uses tmpfs.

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
scripts/upgrade-test run mixed
scripts/upgrade-test rollback
```

The first command builds the optional `mixed` target. It checks the private Go health endpoint and reads the saved project with the original API token from inside the container. Chromium checks the Go summary on the initial Svelte page and on an Inertia request. PHP still controls all public routes. The checks repeat after a reboot.

The second command requires that mixed installation. It builds the default PHP image from the same Git revision, replaces only the Coolify container, checks that the Go binaries are absent and repeats verification and reboot. The upgraded database and volumes stay in place. To return to the stable release, use `scripts/upgrade-test reset`, which restores the whole snapshot. Use `scripts/upgrade-test destroy` to remove the disposable VM.

### Other targets and repeat runs

To test a published PR build, use `scripts/upgrade-test run pr-12345` with the actual PR number. This checks the image tag. A PR tag can change when the PR is updated. Both modes call the shell updater directly. They do not test the update button, release discovery or the backup that the UI starts.

## Results and cleanup

The command exits with an error on a failed check. A successful run prints the verified image. It checks container health, migration status, the running workload, team memberships, the project grant, the database password, the service volume and domain, the original API token, stored resources and deployment history. Chromium signs in and opens the project list in Classic, Svelte and Classic again. After a successful redeployment, the tool restarts the entire VM. It checks the running image, Nginx container, saved data, API and both interfaces again.

- `scripts/upgrade-test verify` repeats the checks and redeploys Nginx.
- `scripts/upgrade-test restart` repeats the VM restart and the checks that follow it.
- `scripts/upgrade-test reset` discards changes since the snapshot and verifies the stable installation. Reset before another run.
- `scripts/upgrade-test destroy` shuts down the guest and deletes its local state, including the snapshot and test credentials. Docker retains its local build cache and image.

VM files are private to the current user under `/tmp/jean/<checkout-name>/upgrade-test`. The directory contains generated credentials. Do not copy it to a report. Destroy the VM before moving the checkout or restarting the host.
