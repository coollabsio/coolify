---
type: security
---
Stopped webhook deployments on a build server of the team after a change of the build settings, until a user with write access on the whole team deploys the application once

- This applies only when a member of the team can change the application but not the whole team
- A change of the Docker image name or tag in the registry counts as a change of the build settings
- An application that builds on a build server needs one such deployment after the update of Coolify
