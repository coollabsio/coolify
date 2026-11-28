---
type: changed
---
Image of the Cloudflare Tunnel integration to `peakimages/cloudflared`, which is more secure and a third of the size of `cloudflare/cloudflared`

- The image has only cloudflared and the CA certificates, without the Debian libraries of the official image that cloudflared does not use, such as glibc and OpenSSL
- The cloudflared binary is compiled without debug symbols, which makes both the image and the cloudflared binary in the Coolify image smaller
- Vulnerable Go modules are patched without waiting for a cloudflared release
- `Update Cloudflare Tunnel` on the `Cloudflare Tunnel` page moves an existing tunnel to the new image
