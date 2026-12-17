---
type: fixed
version: 4.8.0-rc.2
---
Showed only raw Git output when the connection to the Git host broke while Coolify read the Docker Compose file ([#12923](https://github.com/coollabsio/coolify/issues/12923))

- The error now says that it is a network problem between the server and the Git host, and suggests `Shallow clone` when `Clone depth` is `Full history`
