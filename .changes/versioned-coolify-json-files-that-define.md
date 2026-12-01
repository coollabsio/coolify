---
type: added
order: 3
version: 4.8.0-rc.1
---
Versioned `coolify.json` files that define the resources of a project environment ([#12642](https://github.com/coollabsio/coolify/issues/12642))

- A push to the linked branch applies safe changes, and destructive changes wait for approval on the `Config as code` page
- Settings that the file manages are read-only in Coolify, and secret values stay out of the repository
- Export an environment from the `Config as code` page to start
