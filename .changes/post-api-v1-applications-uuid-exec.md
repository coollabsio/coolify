---
type: added
version: 4.8.0-rc.1
---
`POST /api/v1/servers/{uuid}/exec` and `POST /api/v1/applications/{uuid}/exec` endpoints that run a one-shot shell command on a server or in an application container

- They need a token with the new `terminal` permission, which only team admins can create and a `root` token does not include
- The `Terminal API` setting must be on in `Settings` > `Advanced` and in the team settings, both are off by default
