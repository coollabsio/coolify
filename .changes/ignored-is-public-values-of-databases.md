---
type: fixed
---
Ignored `is_public` values `0`, `1`, `"0"`, and `"1"` in `PATCH /api/v1/databases/{uuid}`, so the public proxy did not start or stop immediately

- `is_public: true` without a `public_port` uses the stored port, and the API rejects it when another public database on the server uses that port
