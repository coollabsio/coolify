---
type: fixed
---
Slow loading of every dashboard page, because each page was up to 1.7 MB of uncompressed HTML and ran many database queries ([#12717](https://github.com/coollabsio/coolify/issues/12717))

- The dashboard compresses its responses with gzip
- The changelog loads only when `What's New` opens
- Icons load from one cached file instead of being repeated in every page
- The forms of `New project`, `New team`, `S3 storage`, `Private key`, and `GitHub App` load when their modal opens
- The `Servers` list and resource pages run fewer database queries
