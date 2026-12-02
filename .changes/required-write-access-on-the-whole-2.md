---
type: security
---
Required write access on the whole team to turn on `Builder selection` > build servers for an application

- The check for a Docker image name that another application of the team builds now includes the applications that the member cannot see, and treats names of the same repository (for example `acme/shop` and `docker.io/acme/shop`) as the same
