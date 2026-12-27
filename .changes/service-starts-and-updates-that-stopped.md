---
type: fixed
---
Service starts and updates that stopped after 10 minutes while a large image was still being pulled

- A service start can now run until the SSH command timeout, which is 1 hour by default (`SSH_COMMAND_TIMEOUT`)
- The log now shows the error when a task times out, and no longer looks like it is still running
