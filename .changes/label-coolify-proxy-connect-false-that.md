---
type: added
version: 4.8.0-rc.2
---
Label `coolify.proxy.connect=false` that keeps `coolify-proxy` out of a Docker network, for example an internal network for databases ([#12798](https://github.com/coollabsio/coolify/issues/12798))

- On a standalone server, when the proxy starts, it joins every network of the managed containers except the networks with this label. The label does not remove a network that the proxy configuration declares, and Swarm servers ignore it
