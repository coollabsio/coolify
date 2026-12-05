---
type: security
---
Requested P-384 certificates from Let's Encrypt and created P-384 SSL certificates for databases, the recommended interim until post quantum certificates arrive

- Existing proxies switch after a restart. Caddy replaces each certificate at its next renewal, Traefik uses P-384 for new domains
