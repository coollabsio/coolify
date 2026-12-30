---
type: fixed
---
Unresolved `${VARIABLE}` source of long-syntax bind mounts in `Persistent Storage`, which made their storage backups fail ([#13054](https://github.com/coollabsio/coolify/issues/13054))

- The next deployment changes the source path of the existing storage to the value of the variable, and keeps its backup schedule
- Storage backups of relative bind mounts without `./`, such as `source: data`, use the directory of the resource, and a backup of a source that Coolify cannot resolve names the variable in its error
