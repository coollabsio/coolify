---
type: fixed
---
New `Penpot` and `Penpot with S3` services that never became healthy

- The health checks use tools that the Penpot 2.19 images contain, and the exporter gets the secret key that it now requires
- The admin console of Penpot is off by default, because the template does not include it and sign-up fails without it
