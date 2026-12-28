---
type: security
---
Limited what visitors can do in new services from the `Dograh`, `Forgejo`, `Next Image Transformation`, `Ntfy`, `Shlink`, and `Web Check` templates

- `Forgejo`: registration is off, and `FORGEJO__service__DISABLE_REGISTRATION=false` turns it on
- `Next Image Transformation`: `ALLOWED_REMOTE_DOMAINS` is required
- `Ntfy`: emails go only to verified addresses, and `NTFY_SMTP_SENDER_VERIFY=false` turns this off
- `Dograh`: the call relay reaches only public addresses. Sign-up stays open, so set `ENABLE_SIGNUP=false` after you create your account
- `Web Check`: the port check is off and a rate limit is on. `API_DISABLED_CHECKS` and `API_ENABLE_RATE_LIMIT` change this
- `Shlink`: add the server in the web client with the URL and the API key
- An existing service does not change: set the same variables in its Compose file
