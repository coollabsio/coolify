---
type: added
version: 4.8.0-rc.2
---
Custom Docker build options on applications, such as `--cache-from` and `--cache-to` ([#6485](https://github.com/coollabsio/coolify/issues/6485))

- The `Custom Docker build options` field in the `Build & deploy` settings and the `custom_docker_build_options` API field accept `--add-host`, `--build-arg`, `--cache-from`, `--cache-to`, `--label`, `--no-cache-filter`, `--platform`, `--pull`, `--shm-size`, and `--ulimit` for the Dockerfile, Nixpacks, and Railpack build packs, with the `{{COOLIFY_BRANCH}}`, `{{COOLIFY_RESOURCE_UUID}}`, and `{{SOURCE_COMMIT}}` placeholders
