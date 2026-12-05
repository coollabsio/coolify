---
type: security
---
Requested P-384 certificates from Let's Encrypt and created P-384 SSL certificates for databases, the recommended interim until post quantum certificates arrive

- Existing proxies switch after a restart. Caddy replaces each certificate at its next renewal. For Traefik, `Renew as P-384` on the `TLS Certificates` page replaces the existing certificates
