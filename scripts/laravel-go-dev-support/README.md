# Check Go reads against PHP development data

Start the branch development environment in Jean and wait for the usual PHP seeders to finish. Run this from the checkout on the Docker host with Go 1.27.3 installed.

```bash
scripts/seed-laravel-go-dev
```

The command checks the container mount and requires the local Compose database, the standard root user, the localhost destination and an enabled API. It compiles the working tree for the container architecture and runs the binary with `--request` inside the PHP container. It opens no listener.

PHP adds a **Laravel Go readback** project to the root team and another project with the same name to a separate synthetic account. The root project's staging environment has an application, a service with one container, a PostgreSQL resource, a tag, two disabled scheduled tasks and one disabled backup. No deployment starts. The fixtures stay in the development database. The command reuses them on later runs and fails on conflicting or incomplete fixtures. Keep them separate from real workloads.

The Go checks use read-only queries and short-lived tokens. The script removes its tokens in a `finally` block. It compares all localhost resource names, types and UUIDs with PHP, checks project and environment lists for both teams and verifies missing permissions and cross-team denials. It reports counts without credentials or response bodies.

Use the resources group to check aggregate resource lists and environment membership across teams. An unsupported route fails the check. The script enables `COOLIFY_EXTENDED_API` only for its child processes.

```bash
scripts/seed-laravel-go-dev teams tags tasks backups notifications envs
scripts/seed-laravel-go-dev servers destinations applications services databases resources
scripts/seed-laravel-go-dev --all
```

These checks use the development database. Use `scripts/test-laravel-go` and `scripts/test-laravel-go-extended` for separate compatibility tests with disposable databases. Never run Pest inside the development container.
