---
type: security
prerelease: true
version: 4.8.0-rc.2
---
Updated the image of new SQLite databases from `peakimages/sqlite:3.54.1-v0.3.0` to `peakimages/sqlite:3.55.0-v0.4.0`

- SQLite from `3.54.1` to `3.55.0`, and BusyBox from `1.37.0` to `1.38.0` ([CVE-2026-140044](https://www.cve.org/CVERecord?id=CVE-2026-140044))
- Existing SQLite databases keep their image until you change it on their `General` page
