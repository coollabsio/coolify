---
type: fixed
prerelease: true
---
Repeated change and database restart on each push when `coolify.json` declares a default volume of a database, such as `postgres-data` ([#13070](https://github.com/coollabsio/coolify/issues/13070))

- A default volume that the file does not declare keeps its settings
- An export includes a default volume when its settings differ from what Coolify creates
