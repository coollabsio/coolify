---
type: fixed
---
Private key of a server that the API changed without a connection test

- The API tests the new key and keeps the old key when the test fails. Send `validate_private_key: false` to skip the test
