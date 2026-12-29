---
type: fixed
---
Loss of the containers and volumes of a server when you deleted it on the target instance after a failed transfer

- A target instance that cannot take over management keeps the server as an archive. It runs no scheduled tasks or backups there, its deletion keeps the containers and volumes, and the next transfer replaces it
