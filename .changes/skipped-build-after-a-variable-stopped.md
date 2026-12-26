---
type: fixed
---
Skipped build after a variable stopped being a build-time variable, so the image kept the old value

- A redeploy of the same commit now builds the image again, and `Changes pending` shows that a rebuild is necessary
