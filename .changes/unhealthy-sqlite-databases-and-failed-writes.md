---
type: fixed
version: 4.8.0-rc.1
---
Unhealthy SQLite databases and failed writes of connected applications with `database is locked`, because the health check locked the database

- New SQLite databases use the image `peakimages/sqlite:3.54.1-v0.3.0`, whose health check reads the database without a lock
