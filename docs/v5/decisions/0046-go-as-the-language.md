# Decision 0046: Write Coolify in Go, not Rust

**Status: Accepted**

**Date: 2026-12-07**

## Context

Decision 0026 says that the long-term goal is to write Coolify in Rust.
Sentinel and Flux are Rust today.

Most of the parts that Coolify uses are written in Go: compose-go and the
Compose SDK, the Docker (moby) client, Podman, Caddy, Traefik, gVisor, and
CertMagic. In Go, Coolify can use them as libraries instead of as separate
programs or its own copies.

A Go build of Sentinel and Flux exists (Sentinel branch
`sentinel-go-rewrite-feasibility`). CI publishes it as `-go` image tags next
to the Rust images, for example `main-go`, and a CI job compares the HTTP
endpoints of both builds.

## Decision

- Go is the long-term language of Coolify: Sentinel, Flux, and later the
  application. This replaces the Rust goal of decision 0026.
- The Go build of Sentinel and Flux replaces the Rust build. Coolify pins the
  Go images when the Go build has the same behavior and its memory, CPU, and
  binary size are not worse. Then the Rust code is removed.
- New agent work is written in Go.

## Consequences

- One language for the agents and the libraries that they use.
- Until the switch, a change to Sentinel goes into both builds, or only into
  the Go build when the switch is close.

## Not decided here

- When the application moves from PHP to Go, and with which framework.
  (Decided by [0050](0050-v5-is-the-go-application.md): v5.0, with Laravel Go,
  when Laravel Go is ready.)
