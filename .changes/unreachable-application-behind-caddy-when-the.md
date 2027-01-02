---
type: fixed
---
Unreachable application or refused login behind Caddy when the username of HTTP basic authentication contains a dot, an equals sign, or braces, or ends with a backslash

- The username can be an email address on every version of the Caddy proxy
- On a server with the Caddy proxy, a username that contains `{$` is refused, because Caddy cannot read it
- The `General` page and the API refuse HTTP basic authentication with an empty username or password
- An existing application gets the new label when you save its `General` page and redeploy it
