---
type: security
---
Moved the SFTP connections of backup storages to the OpenSSH client, which uses a post-quantum key exchange

- Connection tests, backup downloads through Coolify, and the deletion of old backups use `mlkem768x25519-sha256` or `sntrup761x25519-sha512` when the SFTP server supports it
- Backup downloads from a server use the SSH connection of the server, with its host key check, Cloudflare Tunnel, and `sudo` for a non-root user
- SFTP servers that offer only SHA-1 algorithms, such as `ssh-rsa` host keys or `diffie-hellman-group1-sha1`, are refused
