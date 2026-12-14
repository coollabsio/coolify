---
type: fixed
---
Cloned the Git repository a second time in each Docker Compose deployment to read the Compose file ([#12879](https://github.com/coollabsio/coolify/issues/12879))

- A deployment reads the Compose file from its own checkout, at the commit that it deploys. A preview that uses the file of the base branch still clones that branch
