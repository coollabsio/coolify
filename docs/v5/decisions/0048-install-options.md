# Decision 0048: Install in one container with SQLite, or with Postgres and Redis

**Status: Accepted, not built**

**Date: 2026-12-07**

## Context

An install today has the Coolify container, Postgres 15, and Redis. A small
install, for example one server for personal projects, needs no separate
database and cache. PostgreSQL 19 was released on 2026-11-19.

The PHP application needs Redis (Horizon) and uses some queries that only
Postgres supports.

## Decision

- Coolify has two install types:
  - **Single container.** One container with the application, the queue, the
    WebSocket server, the terminal server, and a SQLite database. No Redis.
    For one Coolify instance without high availability.
  - **Postgres and Redis.** The Coolify container with Postgres 19 and Redis.
    For larger installs and Coolify Cloud.
- The install script asks for the type. Postgres and Redis is the default for
  an upgrade of an existing install.
- These install types apply to the Go application (decision 0046). The PHP
  application keeps Postgres and Redis.

## Consequences

- A small install uses less memory and has fewer parts.
- Each query and migration must work on SQLite and Postgres. Tests run on
  both.
- Existing installs must move from Postgres 15 to Postgres 19.

## Not decided here

- How an existing install moves from Postgres 15 to 19.
- A move from a single container to Postgres and Redis.
- Backups of the SQLite database.
