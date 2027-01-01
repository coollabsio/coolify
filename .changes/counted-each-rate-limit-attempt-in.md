---
type: security
---
Counted each rate-limit attempt in one atomic step

- Parallel requests cannot pass the limit, and a failed attempt returns its count
