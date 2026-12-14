# Decision 0049: Manage cluster certificates with CertMagic

**Status: Accepted, built in Sentinel `7153214` (not released)**

**Date: 2026-12-07**

## Context

Ingress Nodes serve HTTPS with certificates from one issuer Node for each
cluster (decision 0005). The ACME protocol comes from a library: `instant-acme`
in the Rust Sentinel, `golang.org/x/crypto/acme` in the Go Sentinel. The code
around it is our own: renewal timing, backoff, the DNS check before an order,
sealed storage of keys and the ACME account in Corrosion, challenge answers in
`acme_challenges`, key rotation, and the status of each certificate. It has
about 1,300 lines in Rust and 830 in Go.

ACME changes over time: renewal information (ARI, RFC 9773), shorter
certificate lifetimes, and profiles. Wildcard domains need DNS-01, which is not
built.

Three options were compared:

- **Keep our own logic.** It works, but we follow each ACME change ourselves,
  and DNS-01 is more work.
- **Caddy automatic HTTPS with a shared storage.** Caddy instances that share
  a storage coordinate through locks in that storage. Corrosion has no locks,
  so two Nodes could order the same certificate and hit the rate limits of the
  CA. It also needs a custom Caddy build, and Coolify loses the DNS check and
  the status of each domain. Refused.
- **CertMagic as a library in Sentinel, on the issuer only.** Accepted.

## Decision

- The Go Sentinel manages certificates with
  [CertMagic](https://github.com/caddyserver/certmagic) on the issuer Node.
  Other ingress Nodes do not run it. They read the certificates from Corrosion
  and give them to Caddy with `load_files`, as today.
- A CertMagic storage adapter keeps the data in the existing Corrosion tables
  (`tls_certificates`, `acme_accounts`, `acme_challenges`), with the private
  keys sealed by the cluster key as today. Its lock is local to the issuer,
  because Coolify selects one issuer for each cluster.
- These parts stay ours: the issuer selection by Coolify, the DNS check before
  an order (Sentinel gives CertMagic only domains that resolve to an ingress
  Node), key rotation, and the status report in `system.info.v1`.
- CertMagic handles the renewal timing (with ARI), retries, and the orders.
- It is built in the Go Sentinel only, with the switch to the Go build
  (decision 0046). The Rust build keeps the current code until it is removed.
- During the implementation, check how CertMagic writes HTTP-01 answers, so
  every ingress Node still serves them from `acme_challenges`.

## Implementation

- CertMagic v0.25.6. `certstorage.go` in Sentinel maps its storage keys:
  `certificates/<issuer>/<host>/<host>.crt` and `.key` to the
  `tls_certificates` row, `acme/<issuer>/users/default/` to the
  `acme_accounts` row in the credentials form of the Rust build, and
  `acme/<issuer>/challenge_tokens/<host>.json` to `acme_challenges`. Older
  Sentinel versions read the rows that CertMagic writes, and CertMagic reads
  theirs.
- HTTP-01 answers: CertMagic stores each answer in its storage before it
  asks the CA to validate. The adapter writes the `acme_challenges` row and
  returns only when every ingress Node that the host resolves to serves it.
  CertMagic's own challenge server listens on `127.0.0.1:80` and finds the
  port of Caddy in use. TLS-ALPN-01 is off.
- The certificate metadata (`.json`, with the renewal information) stays in
  the memory of the issuer. A new issuer gets the renewal information from
  the CA again.
- Sentinel gives CertMagic a routed host only after the DNS check, and checks
  again at the `cert_obtaining` event of each order and renewal. The
  `cert_failed` event writes the `failed` status. `next_attempt_at` stays 0,
  because CertMagic does not tell its next retry.
- A key rotation sets the resealed rows to `pending`, and Sentinel forces a
  renewal of each of them.
- Let's Encrypt retries go to its staging CA first.

## Consequences

- Less own ACME code, and ACME changes come with CertMagic updates.
- DNS-01 and wildcard domains can use the DNS providers of CertMagic later.
- One more Go dependency to pin and update.
- When the issuer changes while the old issuer still runs, both can order a
  certificate for a short time, the same as today.

## Not decided here

- DNS-01, wildcard domains, and where the DNS provider credentials are kept.
- Other CAs than Let's Encrypt.
