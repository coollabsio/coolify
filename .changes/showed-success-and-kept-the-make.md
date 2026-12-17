---
type: fixed
version: 4.8.0-rc.2
---
Showed success and kept the `Make it publicly available` toggle on when the public port of a database was already in use, so the next save made the database public again without a proxy ([#12948](https://github.com/coollabsio/coolify/issues/12948))

- The database page now shows that the port is in use and keeps the database private
