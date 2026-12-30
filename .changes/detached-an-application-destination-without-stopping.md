---
type: fixed
---
Containers that kept running on a server after the API removed that server from an application

- Removing a server from an application through the API needs a token with the `deploy` ability
- When the server does not respond, `warnings` names the server and says that the containers may still run there
