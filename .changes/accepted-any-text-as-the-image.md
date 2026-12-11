---
type: fixed
---
Accepted any text as the `image` of a standalone database in the API and on the database `General` page, which saved HTML-encoded values that could not start ([#12738](https://github.com/coollabsio/coolify/issues/12738))

- The API returns `422` when `image` is not a valid image reference
