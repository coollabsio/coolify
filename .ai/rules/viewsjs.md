---
paths:
  - 'resources/{views,js}/**'
---

# Viewsjs

## One experimental badge and one experimental icon
Mark a feature that is not stable yet with `<x-experimental-badge />` in the top right of its page, and its sidebar item with `<x-experimental-icon />`. On a page that mixes stable and experimental parts (such as `Servers & Clusters`), put the icon in the `titleAction` slot (or the `badges` slot of `x-application.settings-section`) of the experimental section heading instead of the page badge. Use the icon nowhere else. Never add another badge, icon, or variant. Svelte canvases use `ExperimentalBadge.svelte`.
