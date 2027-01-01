---
type: fixed
---
Invalid tags when the Docker image creation API received two versions ([#13127](https://github.com/coollabsio/coolify/issues/13127))

- If `docker_registry_image_name` includes a tag or digest, omit `docker_registry_image_tag` to avoid HTTP 422. Otherwise, the API keeps a tag value of `0`
