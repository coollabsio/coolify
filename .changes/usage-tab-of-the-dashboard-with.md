---
type: added
version: 4.8.0-rc.2
---
`Usage` tab of the dashboard with the CPU, memory, disk, and load of each server

- It is under `Dashboard` > `Usage`, and live values stay on the `Metrics` page
- CPU shows the average and the peak of the last hour, and memory shows the current value and the peak of the last hour
- Load shows the 15-minute load average compared with the CPU count of the server, when the Sentinel of the server sends the CPU count
- The values come from the last Sentinel report, and Coolify reads servers with an older Sentinel over SSH
- The disk usage of the last Sentinel report shows when the server cannot be read now
- The `Overview` tab of the dashboard lists under `Needs attention` the unreachable servers, the servers whose disk usage is at the `Advanced` > `Disk usage` > `Notification threshold` of the server, and the servers whose CPU or memory was busy for the last hour
