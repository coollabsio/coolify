---
type: maintenance
version: 4.8.0-rc.1
---
Replaced npm and bun with aube as the package manager, to protect the builds of Coolify against supply chain attacks

- A new dependency version installs 3 days after its release at the earliest, and every install checks the dependencies for malware
- The images build with aube `2.12.1` and run the terminal server on Node.js `26.15.0` instead of `24.24.0`
