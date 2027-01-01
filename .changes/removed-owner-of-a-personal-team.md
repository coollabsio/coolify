---
type: fixed
---
Removed owner of a personal team when a co-owner whose account an invitation created reset the password through email

- The cleanup after a password reset, `user:allow-sso-link`, or the first SSO sign-in changes only the personal team that was created for the account itself
- When the password reset or the command fails, the next try runs the complete cleanup again
