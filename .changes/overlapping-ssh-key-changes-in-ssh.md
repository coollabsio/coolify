---
type: fixed
---
Overlapping SSH key changes in `~/.ssh/authorized_keys` on servers with the Rust coreutils of Ubuntu 26.04, which could lose a key change

- Coolify now locks each change with a file that the shell creates atomically, instead of with `mkdir`
