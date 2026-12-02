---
type: fixed
---
Requests through the proxy stopped with no answer when Coolify connected the proxy to a network whose name sorts before `coolify` ([#12749](https://github.com/coollabsio/coolify/issues/12749))

- On Docker 28 and later, Coolify connects the proxy to destination, application, and service networks with a lower gateway priority, so the default gateway of the proxy does not change
