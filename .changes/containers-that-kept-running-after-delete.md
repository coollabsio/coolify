---
type: fixed
---
Containers that kept running after `DELETE /api/v1/applications/{uuid}/destinations/{destination_uuid}` in the image without PHP

- The request stops the containers on the server first, and the destination stays when the stop fails
