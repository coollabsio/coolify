---
type: fixed
---
Old Docker Compose file of an application after a change of `docker_compose_location` or `base_directory` through the API

- The API loads the file, and saves nothing when it cannot load it
- Changing one of these fields of a Docker Compose application from Git needs a token with the `deploy` ability, because Coolify loads the file on the server
