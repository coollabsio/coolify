# Decision 0047: Remove Flux when the application is Go

**Status: Accepted, not built**

**Date: 2026-12-07**

## Context

Flux is a separate gRPC server in the Coolify container (decision 0021). It
keeps one long-lived TLS connection for each Node, because PHP cannot keep
these connections. Coolify sends each Node command through the internal API of
Flux on 127.0.0.1.

A Go application can keep these connections itself.

## Decision

- When the application is Go (decision 0046), it serves the Sentinel
  connections itself, and Flux is removed.
- The protocol, the public port (7443), and the certificates of the Coolify CA
  stay the same, so Nodes need no change.
- The Flux code moves into the application as a package. It is Go after
  decision 0046.
- Until then, decision 0021 applies.

## Consequences

- One process less in the Coolify container, and no internal API between the
  application and Flux.
- The Coolify application must keep its connections open during a restart or
  upgrade, or Nodes reconnect, as they do after a Flux restart today.

## Not decided here

- More than one application instance with Sentinel connections (roadmap P3).
