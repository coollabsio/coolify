---
type: fixed
version: 4.8.0-rc.2
---
Missing `curl` and `wget` in Railpack images when the `railpack.json` of the repository sets `deploy.aptPackages`, which made healthchecks fail ([#12928](https://github.com/coollabsio/coolify/issues/12928))

- Coolify adds `curl` and `wget` to that list
