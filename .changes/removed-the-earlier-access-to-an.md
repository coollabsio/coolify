---
type: security
---
Removed the earlier access to an account with an unverified email address when a password reset through email proves its owner

- The reset removes the passkeys, two-factor authentication, and API tokens of the account, and the other members and pending invitations of its personal team, and it marks the email address as verified
- Accounts with a verified email address, accounts that sign in with SSO, and the root user keep their setup
- Self-hosted instances send no verification emails, so this applies there to most accounts that signed up with a password and did not reset it through email yet
- When another member took the owner role of the personal team, the account leaves that team, and the next sign-in creates a new personal team only when the account has no other team
- The code that confirms a new email address on the `Profile` page now also marks the address as verified
