---
type: added
version: 4.8.0-rc.2
---
`Security` tab of the dashboard that lists the security findings of all servers, resources, and the team, most severe first

- It shows pending security updates, failed or old patch checks, automatic security updates that are off, fixable host vulnerabilities, changed or unchecked SSH host keys, servers without image scanning, images to update now, databases with a public port, API tokens with root access or no expiry, and members without two-factor authentication
- Only team admins and owners see it, under `Dashboard` > `Security`
- The image scanning page is now the `Vulnerabilities` tab of the dashboard, under `Dashboard` > `Vulnerabilities`, and no longer has its own menu item
- The `Overview` tab of the dashboard lists critical and high findings under `Needs attention`, for team admins
- Each tab shows the number of its items that need attention
- Images to update now show under `Needs attention` for every user who can see the resource, in place of the red callout at the top of the dashboard
