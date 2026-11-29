---
type: fixed
---
Unhealthy SQLite databases and failed writes of connected applications with `database is locked`, because the health check locked the database

- New SQLite databases use the image `peakimages/sqlite:3.54.1-v0.3.0`, whose health check reads the database without a lock
