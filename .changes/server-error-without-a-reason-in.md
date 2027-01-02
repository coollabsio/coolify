---
type: fixed
---
Server error without a reason in the API when Coolify cannot use a GitHub App

- A missing or wrong private key gives `422`, and a GitHub that refuses or does not answer gives `502`, both with the reason
- This applies to the lists of repositories and branches, and to new applications from a private GitHub App
