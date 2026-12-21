---
type: fixed
---
Ran a deployment that a Coolify restart marked failed when its queued job started later ([#12998](https://github.com/coollabsio/coolify/issues/12998))

- A deployment that is already failed, finished, or skipped does not run when its job starts
