---
type: fixed
---
Removed database backups that are still on S3 from the execution history with `Clean deleted entries`, so S3 retention never deleted them ([#13004](https://github.com/coollabsio/coolify/issues/13004))

- The button keeps the executions whose backup is still on an S3 destination
