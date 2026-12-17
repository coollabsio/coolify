# Decision 0050: v5.0 is the Go application, built when Laravel Go is ready

**Status: Accepted**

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

## Not decided here

- Whether the Nodes of the PHP branch ship to users before v5.0, and with
  which version number.
- Whether the old REST API endpoints keep working in v5.0.
- Whether v5.0 manages v4 servers. Decision 0004 supports them permanently, so
  the Go application would need its own v4 server path.
- Which UI ships with v5.0.
