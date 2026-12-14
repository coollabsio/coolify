---
type: fixed
---
Created empty Docker volumes on the source and target servers when a clone with `Clone volume data` copied a persistent storage whose volume does not exist ([#12903](https://github.com/coollabsio/coolify/issues/12903))

- The clone skips the copy of a missing volume, and the first deployment of the clone creates its volume
