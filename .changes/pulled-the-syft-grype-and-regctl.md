---
type: changed
version: 4.8.0-rc.2
---
Pulled the image scanning images from the registry in `Settings` > `Updates` > `Docker registry` ([#12616](https://github.com/coollabsio/coolify/discussions/12616))

- The images keep their release-pinned digests. The separate Alpine image is gone: the Alpine variant of regctl now also sets up the scanner storage, so image scanning works on a server that can reach only one of the two registries
