---
type: fixed
---
Overlapping SSH key changes in `~/.ssh/authorized_keys`, which could lose a key change, on servers with the Rust coreutils of Ubuntu 26.04 and when two changes started together after a crashed change left its lock

- Coolify now locks each change with a file that the shell creates atomically, instead of with `mkdir`
- Only one change clears a lock that a crashed change left, and it checks the age of the lock again before it clears it
- A server whose `~/.ssh` folder the SSH user cannot write now shows that error at once, instead of waiting 30 seconds and reporting that another change is running
