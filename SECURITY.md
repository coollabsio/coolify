# Security Policy

## Supported Versions

Currently supported, maintained and updated versions:

| Version | Supported          | Support Status |
| ------- | ------------------ | -------------- |
| 4.x     | :white_check_mark: | Active Development & Security Updates |
| < 4.0   | :x:                | End of Life (no security updates) |

## Security Updates

We take security seriously. Security updates are released as soon as possible after a vulnerability is discovered and verified.

## Reporting a Vulnerability

If you discover a security vulnerability, please follow these steps:

1. **DO NOT** disclose the vulnerability publicly.
2. Send a detailed report to: `security@coollabs.io`.
3. Include in your report:
   - A description of the vulnerability
   - Steps to reproduce the issue
   - Potential impact

## Scope and Threat Model

Please read this section before you send a report. The severity of a report depends on the security boundary that it crosses.

### Roles and what they can already do

- **Team member**: read-only access to the resources of the team. A member must not see secrets or change anything.
- **Member with access grants**: an admin can give a member more levels (such as write or deploy) on the whole team, on projects, on environments, or on resources. A member with write access on a resource can deploy any Docker Compose file for it, including privileged containers and bind mounts of the host file system. That member therefore has root access to the servers where these resources run. In the root team, this includes the Coolify host when a resource runs on the localhost server. Give write access in the root team only to people that you trust as instance admins.
- **Team admin / owner**: full control of the team's servers. An admin can open a terminal on these servers, deploy any Docker Compose file (including privileged containers and bind mounts of the host file system), run scheduled commands, and read all team secrets. An admin already has root access to every server of the team.
- **API tokens**: a token has the permissions of its abilities. A token with `write` or `root` ability is equal to a team admin. A token limited to projects, environments, or resources is limited like a member with access grants: with `write`, it has root access to the servers where the resources inside its limit run. A token limited to servers can use only the server endpoints of those servers; with `write`, it has root access to those servers, but it cannot create, delete, or transfer servers, or change their IP address, SSH port, or private key.
- **Instance admin** (admin or owner of the root team): already controls the Coolify instance and the server it runs on.
- **Repository and Compose content**: Coolify runs what the configured repository, Dockerfile, or Compose file tells it to run. People who can change this content are trusted for the deployments that use it.

### In scope

- A user who is not logged in can read data, change data, or run code.
- A team member gets write access, runs commands, or reads secrets of their own team.
- A member with access grants reads or changes resources, servers, or credentials outside the grants (for example, places a resource on a server that runs no resource of the grant).
- A user of one team reads or changes resources of another team.
- A team user runs code inside the Coolify container or on the Coolify host, without being an instance admin. Exception: a member with write access on a resource that runs on the localhost server (see the roles above).
- An API token does more than its abilities allow.
- A public webhook or callback can be used without a valid secret or signature.

### Low severity (still welcome)

Please still report these. They are often good findings, and we fix them. Because the attacker already has the same power through normal features, we rate them as low severity:

- Command injection, path traversal, file read or write, or container escape on a server that the attacker's own team manages, when the attack needs the admin or owner role (or a `write` token).
- Problems that need a malicious repository, Dockerfile, or Compose file that a team admin chose to deploy.
- Server-side requests that a team admin can already make from the team's own servers.

If you find a way to reach one of these with less privilege (for example, as a member, from another team, or without login), it is in scope with a higher severity.

### Out of scope

- Attacks that need the instance admin role.
- Reports based only on automated scanner output, without a working attack path.
- Intended behavior that is listed in [Intended behavior](#intended-behavior-not-a-vulnerability).

### Intended behavior (not a vulnerability)

These are design decisions. Do not report them. We close reports about them without a fix.

- **MCP server and API access are separate switches.** On a self-hosted instance, the **MCP server** setting (instance and team) controls `/mcp`. The REST **API access** setting does not control MCP. MCP can read and change resources while REST API access is disabled. To remove MCP access, disable **MCP server** or revoke the token. **Allowed IPs**, token abilities, and the token team still apply to MCP.
- **The Sentinel token authenticates Sentinel pushes.** `POST /api/v1/sentinel/push` has no API token middleware; the Sentinel token of one server is its credential. Only team admins, the instance database, and root on that server (where the Sentinel container has the Docker socket) can read this token. With the token, a sender can make Coolify check that Sentinel over SSH, at most once each hour. Coolify then restarts it only when the real container is stopped, unhealthy, outdated, or not pushing, with the image and the options that Coolify selects. The token holder already has root on that server, so this is not a new access.
- **Build-time variable names on a build server.** The names of build-time variables are passed to the helper shell of a build server, and a name can change how that shell behaves. Using a build server needs team-wide write access, which already gives root on every server of the team, so this is not a new access.
- **A database import runs the SQL of the backup as the database root.** Importing a backup needs write access on the database, which already gives root on its server and the root password of the database. With **Restore users and privileges** off, Coolify skips the system databases of a backup and refuses SQL that visibly changes users or passwords, so an ordinary dump does not replace the credentials. This is not a security boundary: a backup from an untrusted source can still change anything in the database, for example with dynamic SQL. Import only backups that you trust.
- **The Git credential of an application stays connected when its repository changes.** A member with write access on an application can change its repository address. Coolify then uses the deploy key or the private GitHub or GitLab App that is already connected to the application. A team admin selects this credential and gives the write access, so the member can use the credential for each repository that it can read. To limit this, use a deploy key or an app that can read only the necessary repositories.
- **A password reset keeps the setup of an account.** A password reset through email changes the password and ends all sessions. It keeps the passkeys, two-factor authentication, API tokens, and team members, also when the email address of the account is not verified. Self-hosted instances send no verification emails, so a cleanup would remove the setup of users who only forgot their password. Only an account that an invitation created loses this setup, at its first password reset through email. Registration is off by default after the first user signs up. If you turn it on, a user who finds an account for their address that they did not create must check its passkeys, API tokens, and team members after the reset, or ask the instance admin to delete the account.
- **The subscription check on Coolify Cloud is a billing gate.** It applies to page loads only, not to Livewire updates, the REST API, or MCP. It is not a security boundary: every request is still authorized by the team, the role, and the token abilities.

### Severity

Rate the report with the real privilege that the attack needs. If an attack needs the admin role, use `PR:H`. Use `S:C` only when the impact reaches another team, the Coolify instance, or a server that the attacker does not manage.
