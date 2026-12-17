---
type: fixed
version: 4.8.0-rc.2
---
Used the first domain for port-suffixed `SERVICE_URL_*` and `SERVICE_FQDN_*` variables of Docker Compose applications and services, also when another domain has that port ([#12922](https://github.com/coollabsio/coolify/issues/12922))

- Each port variable uses the domain that routes to its port, from the port in the domain or the internal port set on the `Domains` page
