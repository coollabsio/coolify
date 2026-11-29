---
type: added
version: 4.8.0-rc.1
---
A `Status for unknown hosts` setting on the `Proxy` page, to answer unknown domains with 404 instead of 503

- The domains of stopped or deploying resources keep 503, so they keep their search ranking
- New servers use 404, and existing servers keep 503
