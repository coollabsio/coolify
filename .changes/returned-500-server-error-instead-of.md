---
type: fixed
---
Returned `500 Server Error` instead of `409` when parallel API requests created the same environment variable ([#12751](https://github.com/coollabsio/coolify/issues/12751))

- The application bulk update now updates the variable that the other request created
- Parallel requests can no longer save the same team shared variable two times. The upgrade keeps the most recently changed copy of a duplicate team variable and renames the other copies to `KEY_DUPLICATE_<id>`
