---
type: fixed
---
Second run of schedules with several fixed times, such as `0,30 2 * * *`, and of the server checks when daylight saving time ends

- Each fixed local time runs once, and schedules with `*` or `/` in the hour field still run in both hours
