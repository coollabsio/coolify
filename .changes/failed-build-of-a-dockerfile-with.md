---
type: fixed
---
Failed build of a Dockerfile with `# check=error=true`, such as the one that Rails generates, when a build-time variable has a name like `RAILS_MASTER_KEY` ([#13053](https://github.com/coollabsio/coolify/issues/13053))

- Coolify skips only the `SecretsUsedInArgOrEnv` check in such a Dockerfile, and the other checks still fail the build
