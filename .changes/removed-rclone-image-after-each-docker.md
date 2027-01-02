---
type: fixed
---
Removed rclone image after each Docker cleanup on servers with the `overlay2` storage driver, which made the next SFTP, FTPS, or WebDAV backup pull it again ([#13064](https://github.com/coollabsio/coolify/issues/13064))

- The cleanup also keeps the images of applications that are pinned by digest, up to the number of images to keep
- The cleanup also keeps the images of the image scanner on servers where image scanning is on
- The cleanup also keeps the images of GitHub Actions runners on servers where a runner is enabled
