---
type: maintenance
version: 4.8.0-rc.1
---
Replaced npm and bun with aube as the package manager, to protect the builds of Coolify against supply chain attacks

- A new dependency version installs 3 days after its release at the earliest, and every install checks the dependencies for malware
