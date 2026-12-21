---
type: fixed
---
Slow stop of the `coolify-proxy-error-pages` container, which waited for the full Docker stop timeout ([#12994](https://github.com/coollabsio/coolify/issues/12994))

- The container now runs with an init process. A container from an older version is recreated at the next proxy configuration
