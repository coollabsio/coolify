---
type: fixed
---
Missing automatic DNS records for the domains of preview deployments ([#13103](https://github.com/coollabsio/coolify/issues/13103))

- A preview deployment creates the record in the zone with `Automatically configure DNS`, and Coolify removes it when the preview is deleted
