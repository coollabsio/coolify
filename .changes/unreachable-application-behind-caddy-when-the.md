---
type: fixed
---
Unreachable application behind Caddy when the username of HTTP basic authentication contains a dot or an equals sign

- The username can be an email address on every version of the Caddy proxy
- The `General` page and the API refuse HTTP basic authentication with an empty username or password
- An existing application gets the new label when you save its `General` page and redeploy it
