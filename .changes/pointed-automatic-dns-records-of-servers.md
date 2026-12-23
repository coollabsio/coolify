---
type: fixed
---
Pointed automatic DNS records of servers behind a Cloudflare Tunnel to a Cloudflare edge IP, which fails with Cloudflare error 1000 ([#13005](https://github.com/coollabsio/coolify/issues/13005))

- Coolify no longer uses the SSH hostname of the tunnel for DNS records. Set a public IP on the server page, or add the record manually
