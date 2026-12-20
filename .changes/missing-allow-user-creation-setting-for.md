---
type: fixed
---
Missing `Allow user creation` setting for OAuth providers other than generic OIDC, so an authentik login showed `Registration is disabled` ([#12990](https://github.com/coollabsio/coolify/issues/12990))

- Each provider in `Settings` > `OAuth` has the setting. It is off for every provider except generic OIDC, so the providers follow `Registration` in `Advanced` settings until you turn it on
