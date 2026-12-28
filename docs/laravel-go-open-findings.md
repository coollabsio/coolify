# Open findings in the Go backend

These are known problems, copied code and missing proof in `backend/` and in the Svelte interface. They come from a code review on 2026-12-28 and from the open points of all earlier work sessions on this branch. When you fix one, delete its row in the same commit, and delete this file with the last row.

- **Confirmed** means that a test showed the problem, or that the code at the location was read again for this list. **Reported** means that the review found it in the code and nobody checked it again. Check a reported finding before you fix it.
- Paths without a root are in `backend/`. `api/` and `web/` stand for `handlers/api/` and `handlers/web/`. Line numbers are from about commit `0d7571d059` and can move.
- The IDs are names for commits and discussions. They are not in order of priority.
- This file is public. Describe a security problem without the steps to use it.

## Fix first

| ID | Finding | Location | Fix | State |
| --- | --- | --- | --- | --- |
| P1 | 9 page comparison cases fail: 5 in `deployments_sections` and 4 in `gaps_images`. Since `4d8ccff1e6`, Go refuses a deployment to several servers without a Docker image name, and PHP accepts it. | `tests/Support/LaravelGoWeb/pages/` | Give the applications of the cases an image name. Check the refusal in a case for Go, and add the difference to [Intended differences](../backend/README.md#intended-differences) if it is not there. | Confirmed |
| P2 | The comparison `mcp_control` fails since `220353593e`: the start, stop and restart tools give other texts and jobs. After one service restart, Go also has the audit event `api.service.updated` with the actor `api_token` instead of `mcp`. | `tests/Support/LaravelGoWrites/mcp_control.php`, `internal/lifecycle` | Check the audit event first, because it can be a bug. Mark the other differences with `$call->differs(...)`. | Confirmed |
| M1 | `main` has 11 commits that this branch does not have, with security fixes of [#13051](https://github.com/coollabsio/coolify/pull/13051), [#13058](https://github.com/coollabsio/coolify/pull/13058) and [#13059](https://github.com/coollabsio/coolify/pull/13059). A trial merge gives 20 conflicts. | `origin/main` | Merge `main`. Then do the steps in [After the merge of `main`](#after-the-merge-of-main). | Confirmed |
| M2 | The comparisons have never run on GitHub. The workflow starts only for a pull request or by hand. The branch has no pull request, and GitHub knows a manual workflow only when its file is on the default branch. | `.github/workflows/laravel-go.yaml` | Open a draft pull request, or start the workflow on a push to `laravel-go`. Do this before B1. | Confirmed |
| M3 | The daily cleanup of images on `main` does not know the tags `go` and `go-<commit>`, so it deletes these images when they are older than one day. | `scripts/clean-manifests.sh:8`, correct only on this branch | Move the changed line to `main` with a small pull request. | Confirmed |
| B1 | No workflow runs the Svelte type check. The JavaScript tests run only for `main` and `next`, and the paths of `laravel-go.yaml` do not include `resources/js/**`. | `.github/workflows/`, `package.json:9` | Add a job for `check:svelte` and `test:js`. The type check gave 0 errors and 16 warnings. | Confirmed |
| B2 | About 200 places queue a job with a class name and arguments without types. In Go, a wrong argument name becomes an empty value without an error. Some handlers have no JSON tags, so a new field name breaks the job. | `internal/handoff`; `internal/jobs/misc/runners.go:165`, `delete_resource.go:33` | Add a test that compares the class and the names of each `handoff.Job` literal with `ALLOWED` and the PHP constructor. Then add constructors for the jobs with many callers. Keep the format of the queue. | Reported |

## After the merge of `main`

| ID | Work | Location | State |
| --- | --- | --- | --- |
| M4 | Use the same Redis key for used two-factor codes as PHP. #13051 changed the key in PHP, and the comment in Go says that both are the same. | `internal/webauth/two_factor.go:211` | Confirmed |
| M5 | Restore the comparison cases that `8cd251350b` changed. Check each row of [Intended differences](../backend/README.md#intended-differences), because PHP now also has some of these fixes. | `tests/Support/`, `README.md` | Reported |
| M6 | Add `traefik_certificate_resolver` to the text of the MCP tool `manage_application`. | `internal/mcp/server.json` | Reported |
| M7 | Write the migration `2026_12_25_120000_import_missed_service_endpoint_domains` in Go, after [#13055](https://github.com/coollabsio/coolify/pull/13055) is merged. | `database/migrations/` | Confirmed |
| M8 | Compare Go with the fixes of the other open pull requests when they are merged: [#13060](https://github.com/coollabsio/coolify/pull/13060), [#13067](https://github.com/coollabsio/coolify/pull/13067) and [#13075](https://github.com/coollabsio/coolify/pull/13075). | GitHub | Confirmed |

## Security

| ID | Finding | Location | Next step | State |
| --- | --- | --- | --- | --- |
| S1 | The security review did not cover outgoing requests, SQL, HTML output, webhook signatures, secrets in logs, and dependencies. No workflow runs `govulncheck`. | `backend/` | A person reviews these areas. Add `govulncheck` to a workflow. | Confirmed |
| S2 | Loading a Compose file over SSH without a deploy key checks the saved host keys only in the first of its two Git commands. | `internal/loadcompose/git.go:58` | Use the same SSH options for the clone, as #13051 does in PHP. | Confirmed |
| S3 | An email server with the encryption `starttls` also gets the email when it does not offer encryption. | `internal/notify/mail.go:303` | Compare with PHP, then refuse the connection. | Confirmed |
| S4 | The access check for shared variables in a clone and a migration covers only the environment and the project. | `internal/envvars/references.go:91`, `internal/cloneresource` | Decide the rule for server variables, then use it in PHP and Go. | Confirmed |
| S5 | Live connections do not end when the access of a user ends. The realtime server has a call for this, and nothing uses it. | `internal/realtime/api.go:28`, `web/teams/members.go` | Prove it with a test, then use the call. | Reported |
| S6 | The access tests for IDs in the request body are off by default, because they take half an hour for each actor. No run is known since the new structure of the code. | `tests/Feature/LaravelGoAccessTest.php:393` | Run them once now, and then on a schedule. | Confirmed |
| S7 | The build pack `dockerfile` reads and writes the Dockerfile without a check for symbolic links. | `internal/deploy/dockerfile.go:131` | Check if this has an effect outside the helper container. | Reported |
| S8 | The number of WebSocket connections has no limit. | `internal/realtime/connection.go:81` | Add a limit for each address. | Confirmed |
| S9 | A limited member can attach an existing tag of the team that the member does not see. | `internal/tags/tags.go:17` | Fix or accept it. | Confirmed |
| S10 | The import of a server does not check the Docker run options of a database. | `internal/databases/rules.go:47` | Fix or accept it. | Confirmed |
| S11 | A build can use a variable that changed immediately after the approval check. | `internal/deploy/servers.go:95` | Fix or accept it. | Reported |
| S12 | The GitLab connection asks for the wide scope `api`. | `resources/js/inertia/pages/Source/GitOAuth.svelte:99` | Find out if a smaller scope is sufficient. | Confirmed |
| S13 | The rate limit reads and counts in separate steps, so parallel requests can pass it. | `internal/webauth/attempts.go:11` | Count first, in one step. | Confirmed |
| S14 | A member with an access grant can change the repository of an application and still use its deploy key. This is a decision, but `SECURITY.md` does not say it. | `SECURITY.md` | Add it to "Intended behavior". | Reported |

## Different rules in the API and on the pages

First decide which rule is correct. Then move it into one package that both use, as `internal/lifecycle` and `internal/backupschedules` do. Each caller keeps its permissions, answer text and audit event. Use one commit for each area, and compare it with PHP.

| ID | Area | Known differences | Location | State |
| --- | --- | --- | --- | --- |
| O2 | Attach a server to an application | The page needs a reachable server. The API refuses only servers that cannot deploy. | `web/deployments/servers.go:214`, `api/applications/destinations.go` | Confirmed |
| O3 | `PUT` of a volume backup schedule | The API sets each omitted field to its default. It says "create or replace", so this is documented, but a client can lose settings. | `api/storages/backups.go:181` | Confirmed |
| A6.1 | Storages and files | Only the API checks for a used name in a rename. Only the page checks for a second file with the same mount path. The API always deletes the files on the server, and the page asks. The protection of SQLite volumes differs. | `api/storages/storages.go`, `web/volumes/actions.go` | Reported |
| A6.2 | Application settings | The page also turns on the cancel of queued deployments with the cancel of building ones, and the API does not (confirmed). The API changes an invalid container prefix, and the page refuses it. The page does not use `application.RulesFor`. | `web/resources/advanced.go:331`, `api/applications/update.go`, `checks.go` | Reported |
| A6.3 | Server settings | The highest disk usage threshold is 100 in the API and 99 on the page. The API cannot delete the machine at Hostinger. | `api/servers/update.go:35`, `web/servers/settings_actions.go`, `danger.go` | Reported |
| A6.4 | Domains | Two functions look for conflicts and can give different results. | `internal/domains/conflicts.go:36`, `resource.go:14` | Reported |
| A7.1 | Scheduled tasks | The shortest timeout is 1 second in the API and 60 seconds on the page and in `coolify.json`. | `api/tasks/write.go:78`, `web/tasks/tasks.go:179` | Confirmed |
| A7.2 | Tags | The form for a new tag refuses spaces, and the API accepts them. Only `tags.AttachNames` handles two requests at the same time. | `web/tags/tags.go:273`, `web/resources/tags.go` | Reported |
| A7.3 | Notifications | The API can turn on a channel without its fields. The page clears the ntfy login that the selected method does not use, and the API does not. | `api/teams/notifications.go`, `web/notifications/channels.go` | Reported |
| A7.4 | Environment variables | The page refuses to delete a variable that the Compose file uses, and to empty a required one. The API accepts both. | `api/variables/resource.go`, `web/variables/actions.go` | Reported |
| A7.5 | Database settings | The page refuses to publish a stopped database. The API accepts it. The public port starts at 1024 in the API and at 1 on the page (confirmed). | `api/databases/update.go`, `create.go:83`, `web/resources/database_form.go:177` | Reported |
| A7.6 | Cancel of a deployment | The page falls back to the server of the application. The API and the MCP server do not. | `api/deployments/cancel.go`, `internal/mcp/actions.go`, `web/deployments/deployment.go` | Reported |
| A7.7 | Copies without a known difference | Delete of a resource, approval of a preview, secret manager, Git sources, service settings, and the "in use" query of private keys. | The packages with these names in `api/` and `web/` | Reported |
| A7.8 | Compose file that is not loaded | The page refuses the deployment. The API and the MCP server do not check it. | `web/resources/layout_actions.go:215`, `internal/deployqueue` | Reported |

## Defects

| ID | Finding | Location | Fix | State |
| --- | --- | --- | --- | --- |
| F1 | A self-hosted installation has one pool of 4 slots for all queues, as in PHP. Four builds block all other jobs: in a test, a stop waited 32 seconds. | `internal/live/pools.go:33` | Decide if deployments get their own slots. | Confirmed |
| F2 | A limit of concurrent builds above the number of slots has no effect, and nothing tells the user. | `internal/live/pools.go:33` | Show it at the setting. | Confirmed |
| F3 | A deployment usually fails when its SSH connection stops during a command (6 of 8 tests). | `internal/deploy/execute.go` | Connect again and read the result of the command. | Reported |
| F4 | A deployment keeps its build slot while it waits for the proxy and stops the old container. | `internal/deploy/rolling.go:128` | Release the slot after the build. | Reported |
| F5 | Git submodules get the SSH port of the main repository. | `internal/gitclone/hostkeys.go:132`, `import.go:105` | Set the port only for the host of the main repository. | Confirmed |
| F6 | The removal and the update of a Cloudflare Tunnel can fail on a server with a non-root user and without Bash. | `web/serverops/tunnel_service.go:229`, `:311` | Use the outer `sh -c` of #13066. | Reported |
| F7 | The warning about an API token that expires counts as sent when the team has no notification channel. | `internal/jobs/messages/account.go:90` | Mark it only after a channel accepted it. | Reported |
| F8 | The settings pages do not pass the Cloud setting to the code of the jobs. The update check on Cloud does not stop early. | `web/settings/updates.go:26` | Set `Instance.Cloud`. | Confirmed |
| F9 | A page that reloads its status can change the team of the session, also for other tabs. | `resources/js/inertia/components/resource/ResourceLayout.svelte:190`, `internal/webauth/team.go:69` | Do not switch the team for partial reloads. | Confirmed |
| F10 | When a user removes the image name while a deployment waits, the deployment fails late. | `internal/deployqueue/image.go` | Check again at the start of the deployment. | Reported |
| F11 | The internal hostname stays empty after the first deployment until the page is loaded again. | `resources/js/inertia/components/resource/sections/ApplicationGeneral.svelte:181` | Load it again when the status changes. | Reported |
| F12 | Settings in `.env` accept incorrect values: an unknown word counts as on, and an invalid `WORKER_GRACE` becomes 5 seconds. | `internal/config/settings.go:443`, `cmd/coolify/start.go:53` | Write a line to the log. | Confirmed |
| F13 | A save of a variable with the same value can show `Changes pending`. | `web/variables/` | Reproduce it first. | Reported |
| F14 | The page `Workers` shows IDs for failed jobs, and has no button to move the jobs of a node. | `resources/js/inertia/pages/Settings/Workers.svelte` | Decide if users need this. | Reported |

## Risks without a fix or proof

| ID | Finding | Location | Next step | State |
| --- | --- | --- | --- | --- |
| N5 | The upload of a backup to S3 is not proven on a real server. The development VM could not reach the MinIO of the development stack. | Development environment | Let the VM reach MinIO, then run a backup with S3 on. | Confirmed |
| N7 | The main deployment reads the additional servers, and then queues one deployment for each of them. When a user removes a server between these steps, its deployment can still start. Nobody saw this happen. | `internal/deploy/servers.go:265` | Read the server again in the transaction that queues the deployment. | Confirmed in the code |
| T1 | No upgrade test in a VM is known since Go has one program and new migrations (`eb122b3b1d`). | `scripts/upgrade-test` | Run `run go`, `rollback` and the restart checks on the commit that you want to release. | Confirmed |
| T2 | The packages with shared rules have no Go tests of their own. Comparisons cover parts of them. | `internal/{lifecycle,additionalservers,createapplication,backupschedules,destinations,databases}` | Test the refusals before the comparisons go away. | Confirmed |
| T3 | The SQL check skips statements that the code builds at run time, 434 on 2026-12-28. | `internal/sqlcheck` | Find the statements with a variable table or column first. | Confirmed |
| T4 | About 290 direct `UPDATE` and `DELETE` statements skip the hooks, the audit events and the soft delete. Many are intended, but nobody reviewed them. | `backend/` | Review them for each table. | Reported |
| T5 | Some short reads take no row lock since the typed models. | `web/servers`, `internal/jobs` | Test parallel requests. | Reported |
| T6 | The terminal and the live updates were not tested in a browser since Go has one program. | `coolify start` | Test them in the VM of T1. | Reported |
| T7 | The Go tests are slow. With the race detector, `TestNodesTakeTheJobsOfAKilledNode` takes 63 of about 80 seconds. | `internal/live` | Make the time limits of the test shorter. | Reported |
| T8 | The load test did not cover Git clones, Railpack and remote servers. | Test VM | Repeat it with these cases. | Reported |
| T9 | One case of `deployments_source` failed because of a different `updated_at`. | `tests/Support/LaravelGoWeb/pages/` | Run it again together with P1. | Reported |

## Before the PHP code goes

| ID | Work | Location | State |
| --- | --- | --- | --- |
| D1 | Decide how long users can go back to PHP. D2, D3 and the queue format of B2 depend on this. | [Roadmap](laravel-go-roadmap.md#before-go-serves-customers) | Open decision |
| D2 | PHP writes six files that Go reads. Go must own them. Until then, a table that only Go has cannot get an entry in `models.json`, although the guide of the models asks for it. | `internal/apiwrite/{models,patterns}.json`, `internal/live/queues.json`, `bootstrap/web/generated.json`, `internal/export/fields.json`, `internal/servertransfer/decisions.json` | Confirmed |
| D3 | Save the results of PHP as test data for the server transfer, `coolify.json`, variables and backups. | `tests/Support/` | Reported |
| D4 | Two migrations use code of the application. A later change of this code also changes old upgrades. | `database/migrations/2026_08_28_000000_*.go:28`, `2026_11_26_160000_*.go:57` | Confirmed |
| D5 | Remove the workaround for the migration that hangs, after a release fixes [laravel/go-framework#1034](https://github.com/laravel/go-framework/issues/1034). | `DEVELOPMENT.md:215` in the root | Confirmed |

## Structure of the Go code

| ID | Finding | Location | Fix | State |
| --- | --- | --- | --- | --- |
| B3 | Go page data and the Svelte types have no contract. A new name in Go passes both compilers. | `internal/inertia/page.go:23` | Start with Go structs and generated TypeScript for the shared data: toasts, `auth` and layouts. Keep the order of the keys and the partial reloads. | Reported |
| C1 | The check for a functional server has 8 or more copies. One of them excludes only `1.2.3.4`, and not an empty address, `0.0.0.0` or `::`. | Wrong: `web/backups/instance.go:110`. Correct: `internal/apiview/databases.go:166`, `internal/remote/server.go:115`, `internal/teamresources/rows.go:31` | One Go function and one SQL constant | Confirmed |
| C2 | 14 files choose between `standalone_dockers` and `swarm_dockers` to find a server, and they handle deleted servers differently. The SQL for "service is starting" has 4 copies, and the order of the statuses has 2. | `internal/deploy/scan.go:18`, `internal/previews/previews.go:169`; `internal/apiview/services.go:33`, `internal/mcp/inventory.go:155`; `internal/resourcestatus/status.go:38`, `internal/containerstatus/aggregate.go:18` | Shared helpers. Keep the choice about deleted servers visible, because some differences can be intended. | Reported |
| C3 | PHP text functions with the same name behave differently. One `trim` misses some invisible characters, two `blank` functions remove too many, one `limit` counts characters instead of display width, and four `filled` functions mean "true". | `internal/compose/php/scalar.go`, `internal/apiwrite/php.go`, `internal/webform/webform.go`, `internal/schedule/delivery.go` | Correct the wrong ones, and move the shared rules to `internal/phpvalue`. | Reported |
| C4 | There are three packages for toasts and errors. `ErrorText` shows an unknown error in one and answers `500` in another. Two `Refusal` types do not know each other. | `internal/webshell`, `internal/webaction`, `internal/webform` | Merge the toasts and `Refusal`. Give the two error rules different names. | Reported |
| C7 | Three long functions each do several tasks. | `web/domains/domains.go:608`, `internal/containerstatus/report.go:93`, `web/dashboard/backups.go:353` | Split each one at its next change. | Reported |
| C8 | This code has no caller. | `internal/envvars/owner.go:231` (`ReachesContainer`), `handlers/webhooks/delivery.go:329` (`dispatch`), `web/servers/server.go:118` (`CanHostResources`), `internal/compose/application_labels.go:210` (`WWWCounterpart`), `internal/compose/php/scalar.go:126` (`numberTrim`), `internal/export/stored.go:138` (`DockerfileHealthCheck`), `internal/gitsource/github.go:64` (`WebhookSecret`), `resources/js/inertia/components/ui/ResourceHeadingTabs.svelte` | Delete it. | Confirmed |

## Structure of the Svelte interface

Paths are in `resources/js/inertia/`.

| ID | Finding | Location | Fix | State |
| --- | --- | --- | --- | --- |
| C5.1 | Eight wrappers of `fetch` handle a network error differently: one returns nothing, one throws, others show a toast. Toasts have two shapes. | `components/*/api.ts`, `components/team/request.ts`, `components/resource/section.ts`, `lib/confirmation.ts` | One `lib/http.ts`. Then use one shape of a toast in Go. | Reported |
| C5.2 | 16 files copy the check for unsaved changes. | For example `pages/Server/Show.svelte`, `pages/Source/Github.svelte` | `lib/formState.svelte.ts`. Keep fields that save immediately separate. | Reported |
| C5.3 | Five pages copy the save of the list view. | `pages/Project/{Index,Show,Resources}.svelte`, `pages/Tags/Show.svelte`, `pages/Server/Index.svelte` | One `saveListView(url, mode)` | Reported |
| C5.4 | The two domain editors share about 150 lines. The DNS check of previews can run two times at once. | `components/resource/sections/{Domains,ServiceDomains}.svelte`, `components/previews/PreviewDomains.svelte` | Move the DNS check, the listener and the conflict steps to `sections/domains/client.svelte.ts`. | Reported |
| C5.5 | Two lists read new data each second, also in a hidden tab. | `components/scheduled-tasks/TaskExecutions.svelte`, `components/server/maintenance/DockerCleanupExecutions.svelte` | Use `lib/livePoll.ts`. | Reported |
| C6 | `running:unhealthy` is green in the resource table and a warning on the canvas. | `pages/Project/Resources.svelte:128`, `../environment-canvas.js:576` | Send the label and the tone from Go. | Confirmed |

## Leave these alone

The review checked these and found no reason to change them:

- `internal/apiwrite` has a wide scope, but its records, units and hooks need each other. A split or a new name changes about 850 files and no behavior.
- PHP class names on the queue stay, because an installation can go back to PHP.
- `php.Array` and `phpvalue.Map` have different keys, and the three JSON decoders have different number handling.
- `Call.Find` and `resourcepage.ByUUID` have different access rules.
