---
type: security
---
Required a verified provider email for new accounts from social sign-in providers

- Each provider in `Settings` > `OAuth` has the `Require verified email` setting. It is on by default for every provider except authentik, which sends unverified emails by default
- Linking to an existing account always needs a verified email
- Existing users and their linked sign-in identities do not change and keep signing in
