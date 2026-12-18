---
type: fixed
---
Failed uploads to slow SFTP backup storages with `Interrupted system call`, which marked the storage unusable ([#12963](https://github.com/coollabsio/coolify/issues/12963))

- A signal to the queue worker during the upload no longer stops the transfer
