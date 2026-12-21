---
type: fixed
---
Showed a multi-server application as `Exited` and switched it back each minute while one of its additional servers was unreachable ([#13002](https://github.com/coollabsio/coolify/issues/13002))

- The application now shows `Degraded`, and only its destination on the unreachable server is marked exited
