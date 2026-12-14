---
type: fixed
---
Accepted invalid CPU limits, CPU sets, exposed ports, and persistent storage mount paths in the API ([#12735](https://github.com/coollabsio/coolify/issues/12735))

- The API and the UI now reject a CPU limit that is not a number, a port outside 1-65535, and a mount path that is not absolute or that has a `..` segment
