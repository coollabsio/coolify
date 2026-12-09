---
type: fixed
---
Failed status checks of the whole server after `Convert To Database` or `Convert To Application` on a running service part, until the service restarted ([#12777](https://github.com/coollabsio/coolify/issues/12777))

- The converted part shows the status of its running container, and one failing resource no longer stops the proxy, Sentinel, and log drain checks of the server
