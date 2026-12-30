# Decision 0047: Remove Flux when the application is Go

**Status: Accepted, amended 2026-12-29, the connections are built (roadmap G5), Flux is not removed yet (G9)**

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

## Amendment (2026-12-29): where the connections live

- **Process.** `coolify server` owns the Node connections. It already runs the
  terminal and the live logs, so these call the connection directly.
- **Worker.** `coolify worker` runs the deployments and backups in a separate
  process. It reaches the connections through a Unix socket of the server, with
  the Protobuf messages of the Sentinel protocol. The JSON API, the events
  webhook, and the internal token of Flux are removed.
- **One interface.** The connection code is its own package. Callers use one Go
  interface and do not know which process or host has the connection.
- **Protocol package.** Coolify imports `github.com/coollabsio/sentinel/protocol`,
  the same package that Sentinel uses. It is part of the Sentinel module, so one
  version gives the binary and its protocol. Coolify then also gets the minimum
  versions of the modules that both use, for example `modernc.org/sqlite`.
- **A dropped connection does not fail a command.** Coolify waits for the Node
  and sends the same command ID again. Sentinel runs one command at a time
  across all connections of a Node, so the repeated command waits for the
  active run and gets the stored result. Sentinel reports
  `command_interrupted` when it restarted during the command. Coolify then
  checks the state of the Node, and does not run the command again blindly.
- **Commands that Sentinel does not store** (for example commands with secrets)
  get a state check before Coolify sends them again.
- **Cloud.** Forwarding between hosts comes later. A Node can connect to one
  host while its deployment runs on another host. The interface allows this
  from the start.

Refused:

- **An own process (`coolify control`).** It protects only against a crash of
  the web server. An upgrade restarts the container in each case. Look at this
  again when the restart test shows that running deployments fail, or when
  Cloud needs it.
- **The worker.** It stops and drains for its own reasons, and Cloud has many
  workers.

## As built (2026-12-30)

The code is in `backend/internal/nodelink`. Callers use `Send` with a `Link`.
`coolify server` has the `Server`, and other programs have the `Client`.

- **Credential.** Sentinel gets a credential for 15 minutes that has an HMAC of
  `APP_KEY` in place of a signed JWT, so there are no signing keys. It ends
  early when the Sentinel token of the Node changes. Each connection checks its
  token again every 30 seconds, so there is no call to revoke a connection.
- **Certificates.** The server reads its certificate from the database and
  keeps it in memory. It writes no key files.
- **Socket.** `POST /nodes/<uuid>/commands` on `/run/coolify/nodes.sock`, with
  the Protobuf messages. Only the user of Coolify can open the socket.
- **Unknown result.** `Send` returns `ErrOutcomeUnknown` when Sentinel may have
  run the command and no result came. The caller must then check the state.
- **Before login.** The port is public. The server limits the size of the
  headers and the credential, and closes connections without a stream.
- **Cloud.** A host does not mark a Node offline, because the Node can be
  connected to another host. This needs the forwarding of roadmap P3.

A stop command of 40 seconds survived a restart and a `kill -9` of the server.
Two callers with the same command ID got one result.

## Not decided here

- How the forwarding between application instances works (roadmap P3).
