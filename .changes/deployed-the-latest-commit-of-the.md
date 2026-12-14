---
type: fixed
---
Deployed the latest commit of the branch on `Restart` instead of the running commit, so a restart undid a rollback ([#12780](https://github.com/coollabsio/coolify/issues/12780))

- `Restart` uses the commit or image tag of the last successful deployment, unless the repository, branch, `Git Commit SHA`, or Docker image changed since then
