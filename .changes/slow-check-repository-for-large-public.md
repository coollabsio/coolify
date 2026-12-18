---
type: fixed
---
Slow `Check Repository` for large public and private repositories, because `Smart Scan` downloaded the content of every file

- `Smart Scan` now downloads only the Dockerfiles and the env example files that it reads
- `Check Repository` shows the branch at once, and `Smart Scan` then runs on its own and shows its progress
