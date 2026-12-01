---
type: fixed
---
Served the page of a directory without a redirect to the URL with a trailing slash in the default nginx configuration of static sites, so relative links in that page did not work ([#12739](https://github.com/coollabsio/coolify/issues/12739))

- A directory URL without a trailing slash, such as `/folder`, now redirects to `/folder/`. Applications with a saved custom nginx configuration keep it: click `Generate default` under `Custom Nginx configuration` to get the new one
