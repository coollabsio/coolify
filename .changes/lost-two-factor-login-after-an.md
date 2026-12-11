---
type: fixed
---
Lost two-factor login after an `APP_KEY` rotation

- `php artisan app-key:reencrypt` re-encrypts the two-factor secrets and recovery codes of users
