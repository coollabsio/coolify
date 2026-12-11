---
type: fixed
---
Deleted all API tokens of a user after a password change or reset ([#12838](https://github.com/coollabsio/coolify/issues/12838))

- A password change signs out every session and keeps the API tokens. The `Password` section of the profile links to `API tokens`, to check them
