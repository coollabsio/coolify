---
type: fixed
---
Showed the vulnerabilities of old images on the `Security` page of Docker Compose applications after `Scan now`, when an image tag pointed to another image than the containers run ([#12772](https://github.com/coollabsio/coolify/issues/12772))

- `Scan now` and the scan after a deployment scan the image IDs that the containers of an application run. Results of images that no container runs stay as history
