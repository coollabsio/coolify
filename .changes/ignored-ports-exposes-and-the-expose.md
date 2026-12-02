---
type: fixed
---
Ignored `ports_exposes` and the `EXPOSE` port of the Dockerfile when an application was created through `POST /api/v1/applications/dockerfile` ([#12734](https://github.com/coollabsio/coolify/issues/12734))

- The request value is used first, then the first `EXPOSE` port, then port 80
