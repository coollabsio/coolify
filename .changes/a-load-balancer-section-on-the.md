---
type: added
order: 2
version: 4.8.0-rc.1
---
A `Load balancer` section on the `Scaling` page of an application, to choose how the proxy shares the requests between the replicas

- The strategies are `Round robin`, `Least connections`, `Fastest response`, and `Client IP`
- `Sticky sessions` keep each visitor on one replica with a cookie, which can have a custom name
