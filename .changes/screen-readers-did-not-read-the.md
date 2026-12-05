---
type: fixed
---
Screen readers did not read the name field of a delete confirmation, the result of each step in `Validate connection` of a server, the title of a dialog after the page updated, or a notification while a dialog was open

- The name field has a label, and each validation step names its status: done, failed, in progress, or waiting
- Dialogs, such as `Validate and configure`, `Proxy Startup Logs`, and the confirmation and form dialogs, keep their name when the page updates
- Notifications stay announced while a dialog is open, and the dialog keeps the keyboard focus
