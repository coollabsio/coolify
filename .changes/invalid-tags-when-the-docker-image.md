---
type: fixed
---
Invalid tags when the Docker image creation API received two versions ([#13127](https://github.com/coollabsio/coolify/issues/13127))

- The API returns HTTP 422 when the image name includes a tag or digest and a separate tag is set. A separate tag of `0` keeps its value
