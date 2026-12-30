# Decision 0050: v5.0 is the Go application, built when Laravel Go is ready

**Status: Accepted, amended 2026-12-29**

**Date: 2026-12-07**

## Context

The `v5-progress` branch adds Nodes and clusters to the PHP application.
Decision 0046 makes Go the long-term language, but leaves open when the
application moves and which version it is.

The plan is to write the application with Laravel Go. Laravel Go is not ready
for Coolify yet: two-factor authentication, passkeys, global scopes, and email
verification are missing.

## Decision

- v5.0 is the Coolify application written again in Go, with Laravel Go.
- The rewrite starts when Laravel Go has what Coolify needs, at least
  two-factor authentication, passkeys, global scopes, and email verification.
  Until then, there is no rewrite work on the application.
- The decisions in this directory are the reference for the Go application:
  the behavior, the data model, and the Sentinel protocol carry over. The PHP
  code does not.
- v5.0 upgrades an existing install in place and moves its data
  automatically. Users do not create their resources again.
- Sentinel and Flux move to Go first (decision 0046), so the agents on the
  servers need no change when the application moves.

## Consequences

- Decisions 0047 (no Flux) and 0048 (install types) apply to v5.0.
- Work on the PHP application until then must keep its data in a form that
  the v5.0 upgrade can read.
- The start date depends on Laravel Go, not on us.

## Amendment (2026-12-29): the port starts now

The branch `laravel-go` has the v4 part of Coolify in Go, with two-factor
authentication, passkeys, and email verification. The reason to wait is gone.

- **Start.** The port of the Nodes to Go starts now, on `v5-progress`.
  `laravel-go` is merged into `v5-progress` often, and only in this direction.
  Changes to v4 behavior go to `laravel-go` or `next`, not to `v5-progress`.
- **PHP Node code.** It is a reference. It gets no new features, and it does
  not ship to users.
- **Not a line by line port.** These decisions, the Sentinel protocol, and the
  data of the Svelte pages stay the same. The code can be simpler.
- **v4 servers.** v5.0 manages them, as decision 0004 says, with the code of
  `laravel-go`.
- **Interface.** v5.0 ships only the Svelte interface.
- **REST API.** The endpoints of `/api/v1` keep working.
- **Schema.** The Node migrations were never released. A few new Go migrations
  for PostgreSQL and SQLite replace them, and the v5 test installs are reset.
  Released migrations do not change.

## Amendment (2026-12-30): four migrations, without a reset

- `2026_12_30_100000` to `2026_12_30_100300` replace the 91 migrations: the
  Flux certificates, the clusters and Nodes, the workloads, and the columns on
  shared tables. PHP and Go have the same files. Other decisions still name the
  old migrations.
- The final schema is the same as before, so the PHP reference code still runs
  on it, and a database with all 91 migrations needs no reset. Its
  `migrations` table gets the four new names in place of the old ones. Without
  that change, the next start of the install fails, because the tables exist.
- The Flux columns stay until the PHP Node code is deleted (G9 of the roadmap).
- The Go models have no hooks yet. A write that needs a hook of `Node`,
  `NodeStack`, or `NodeWorkload` fails until its area is ported.

## Not decided here

- The release date, and the beta stages of v5.0.
