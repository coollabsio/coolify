---
type: fixed
---
Old start command after a redeploy of the same commit for Railpack and Nixpacks applications ([#13052](https://github.com/coollabsio/coolify/issues/13052))

- A changed start command builds the image again
- A changed `RAILPACK_*` or `NIXPACKS_*` variable also builds the image again when it is not available at build time
- The next redeploy or restart repairs an application that still runs an old start command
