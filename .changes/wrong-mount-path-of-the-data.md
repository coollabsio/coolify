---
type: fixed
prerelease: true
---
Wrong mount path of the data volume for PostgreSQL 17 and older databases that `coolify.json` creates ([#13070](https://github.com/coollabsio/coolify/issues/13070))

- New databases mount it at `/var/lib/postgresql/data`, where these images keep their data
- Existing databases keep their mount path
