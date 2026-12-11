---
type: fixed
---
Returned an HTML `500` page instead of a `422` JSON error when an API request added or renamed a persistent storage to a name that another storage of the resource uses, and showed a database error when the `Add` volume form used such a name ([#12753](https://github.com/coollabsio/coolify/issues/12753))
