---
type: fixed
---
Unreachable application or refused login behind Caddy when the username of HTTP basic authentication contains a dot, an equals sign, or braces, or ends with a backslash

- The username can be an email address on every version of the Caddy proxy
- On a server with the Caddy proxy, a username that Caddy cannot read is refused, for example with `{$`, a `#` at the start, or a backtick together with a double quote
- The `General` page and the API refuse HTTP basic authentication with an empty username or password
- An existing application gets the new label when you save its `General` page and redeploy it
