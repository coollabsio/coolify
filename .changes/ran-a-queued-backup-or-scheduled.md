---
type: fixed
---
Ran a queued backup or scheduled task after its schedule was disabled ([#13014](https://github.com/coollabsio/coolify/issues/13014))

- A scheduled run of a disabled database backup, volume backup, or scheduled task is skipped when its job starts. `Back up now` and `Execute now` still run
