---
type: fixed
---
Refused `git://` URLs of public repositories in the `New resource` page and in `POST /applications/public`, which answered with a `500` error

- A `git://` URL that cannot be read gets a validation error
