---
type: fixed
---
GitHub Actions runners that ignored jobs with the `X64` or `ARM64` label ([#13045](https://github.com/coollabsio/coolify/issues/13045))

- Each runner registers the architecture label of its server, `x64` or `arm64`, and takes only jobs for that architecture
