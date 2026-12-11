---
type: fixed
---
Returned some API validation errors as a string instead of a list of messages

- Each field in `errors` of a 422 response is a list of messages on all application, database, and service routes
- Each field error is a list of messages, as the API documentation shows
