---
type: security
---
Tightened the safety check of PostgreSQL backup imports

- The check reads SQL comments, quoted text, and the end of table data as psql does
