---
type: security
version: 4.8.0-rc.1
---
Required an admin approval for each commit of a fork pull request before its preview deploys

- With `Public pull request deployments` on, a new fork commit waits on the `Preview Deployments` page until an admin approves it, also for existing applications
- Set `Require approval for fork pull requests` to `Not required` to deploy without approval
