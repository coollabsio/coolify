---
type: fixed
---
Removed owner of a personal team when a co-owner whose account an invitation created reset the password through email

- The cleanup after a password reset, `user:allow-sso-link`, or the first SSO sign-in changes only the personal team that belongs to the account itself
- When another member took the owner role of that personal team, the account leaves the team
- When the password reset or the command fails, the next try runs the complete cleanup again
