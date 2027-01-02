---
type: security
prerelease: true
---
Kept the own value of a preview variable, also an empty one, when an apply of `coolify.json` does not change it

- An empty preview value no longer gets the production value after an unrelated change
- When the file starts to set the production value, the preview keeps its own value, and the next plan shows the difference
