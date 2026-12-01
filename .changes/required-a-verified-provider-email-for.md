---
type: security
---
Required a verified provider email for new accounts from social sign-in providers

- Each provider in `Settings` > `OAuth` has the `Require verified email` setting, which is on by default. Linking to an existing account also needs a verified email, except for the first sign-in of a user who signed in with OAuth before the upgrade and has no password
- Existing users and their linked sign-in identities do not change and keep signing in
