---
type: changed
---
`is_usable` of S3 storages in the API of the image without PHP, to need a connection test

- `is_usable: true` and a changed connection of a usable storage start the test, and a failed test gives a `422` and saves nothing
- A database backup schedule can only get usable storages, or the ones that it already has
