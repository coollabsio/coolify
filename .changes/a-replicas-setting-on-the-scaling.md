---
type: added
order: 1
version: 4.8.0-rc.1
---
A `Replicas` setting on the `Scaling` page of an application, to run up to 20 containers on one server with Docker Compose replicas ([#3862](https://github.com/coollabsio/coolify/discussions/3862))

- The proxy shares the traffic between the replicas, and a deployment waits until every replica is healthy
- Replicas need one server, no port mappings, no consistent container name, and no custom IP address
- A Docker Compose application can set `deploy.replicas` or `scale` for a service, which Coolify rejected before
