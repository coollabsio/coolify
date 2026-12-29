# Open findings in the Go backend

These are known problems, copied code and missing proof in `backend/` and in the Svelte interface. They come from code reviews on 2026-12-28 and 2026-12-29 and from the open points of all earlier work sessions on this branch. When you fix one, delete its row in the same commit, and delete this file with the last row.

- **Confirmed** means that a test showed the problem, or that the code at the location was read again for this list. **Reported** means that the review found it in the code and nobody checked it again. Check a reported finding before you fix it.
- Paths without a root are in `backend/`. `api/` and `web/` stand for `handlers/api/` and `handlers/web/`. Line numbers are from about commit `0d7571d059`, or `2f3ca6d010` for the IDs that start with R, and can move.
- The IDs are names for commits and discussions. They are not in order of priority.
- This file is public. Describe a security problem without the steps to use it.

## Fix first

| ID | Finding | Location | Fix | State |
| --- | --- | --- | --- | --- |
| P1 | 9 page comparison cases fail: 5 in `deployments_sections` and 4 in `gaps_images`. Since `4d8ccff1e6`, Go refuses a deployment to several servers without a Docker image name, and PHP accepts it. | `tests/Support/LaravelGoWeb/pages/` | Give the applications of the cases an image name. Check the refusal in a case for Go, and add the difference to [Intended differences](../backend/README.md#intended-differences) if it is not there. | Confirmed |
| M2 | The comparisons have never run on GitHub. The workflow runs them each night on `next` or by hand, and GitHub knows both only when the file is on the default branch. A pull request checks only Go. | `.github/workflows/laravel-go.yaml` | Move the workflow to `main`, or run the scripts on a developer computer before a Go release. Fix P1 first, because it fails the nightly run. | Confirmed |
| B1 | No workflow runs the Svelte type check. The JavaScript tests run only for `main` and `next`, and the paths of `laravel-go.yaml` do not include `resources/js/**`. | `.github/workflows/`, `package.json:9` | Add a job for `check:svelte` and `test:js`. The type check gave 0 errors and 16 warnings. | Confirmed |
| B2 | About 200 places queue a job with a class name and arguments without types. In Go, a wrong argument name becomes an empty value without an error. Some handlers have no JSON tags, so a new field name breaks the job. | `internal/handoff`; `internal/jobs/misc/runners.go:165`, `delete_resource.go:33` | Add a test that compares the class and the names of each `handoff.Job` literal with `ALLOWED` and the PHP constructor. Then add constructors for the jobs with many callers. Keep the format of the queue. | Reported |

## After the merge of `main`

| ID | Work | Location | State |
| --- | --- | --- | --- |
| M5 | Restore the comparison cases that `8cd251350b` changed. Check each row of [Intended differences](../backend/README.md#intended-differences), because PHP now also has some of these fixes. | `tests/Support/`, `README.md` | Reported |
| M8 | Compare Go with the fixes of [#13060](https://github.com/coollabsio/coolify/pull/13060), [#13067](https://github.com/coollabsio/coolify/pull/13067) and [#13075](https://github.com/coollabsio/coolify/pull/13075). They are merged, and this branch has their PHP code. | `backend/` | Confirmed |

## Security

| ID | Finding | Location | Next step | State |
| --- | --- | --- | --- | --- |
| S1 | The security review did not cover outgoing requests, SQL, HTML output, webhook signatures, secrets in logs, and dependencies. No workflow runs `govulncheck`. | `backend/` | A person reviews these areas. Add `govulncheck` to a workflow. | Confirmed |
| S4 | The access check for shared variables in a clone and a migration covers only the environment and the project. | `internal/envvars/references.go:91`, `internal/cloneresource` | Decide the rule for server variables, then use it in PHP and Go. | Confirmed |
| S6 | The access tests for IDs in the request body are off by default, because they take half an hour for each actor. No run is known since the new structure of the code. | `tests/Feature/LaravelGoAccessTest.php:393` | Run them once now, and then on a schedule. | Confirmed |
| S7 | The build pack `dockerfile` reads and writes the Dockerfile without a check for symbolic links. | `internal/deploy/dockerfile.go:131` | Check if this has an effect outside the helper container. | Reported |
| S8 | The number of WebSocket connections has no limit. | `internal/realtime/connection.go:81` | Add a limit for each address. | Confirmed |
| S9 | A limited member can attach an existing tag of the team that the member does not see. | `internal/tags/tags.go:17` | Fix or accept it. | Confirmed |
| S10 | The import of a server does not check the Docker run options of a database. | `internal/databases/rules.go:47` | Fix or accept it. | Confirmed |
| S11 | A build can use a variable that changed immediately after the approval check. | `internal/deploy/servers.go:95` | Fix or accept it. | Reported |
| S12 | The GitLab connection asks for the wide scope `api`. | `resources/js/inertia/pages/Source/GitOAuth.svelte:99` | Find out if a smaller scope is sufficient. | Confirmed |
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
| F15 | A local backup file that Coolify could not delete stays forever when the schedule has no local retention limit. PHP and volume backups have the same problem. | `internal/jobs/backups/retention.go` | Decide if the cleanup deletes such a file without a limit. | Confirmed |

## Speed

| ID | Finding | Location | Fix | State |
| --- | --- | --- | --- | --- |
| R25 | Each refresh of a deployment log redacts all lines again. | `web/deployments/logs.go:173` | Prepare the secrets once, then send only new lines. | Confirmed |
| R26 | Each open page of a resource loads the full log of the last deployment every 10 seconds. | `internal/application/snapshot.go:571` | Read only the necessary columns. | Confirmed |
| R27 | The deployment history loads the full logs of its rows. | `web/deployments/history.go:198` | Select the columns. | Confirmed |
| R28 | The API list of applications runs several queries for each application. | `internal/apiview/application.go:106` | Apply the limit first, then group the queries. | Confirmed |
| R29 | The template bundle of 1.5 MB comes from Redis on each use. | `internal/composestore/templates.go:99` | Read a small version key first. | Reported |
| R30 | An environment page loads the security data of the full team. | `internal/vulnerabilities/markers.go:30` | Filter in SQL. | Reported |
| R31 | The dispatcher joins all resources for each 100 schedules. | `internal/jobs/backups/manager_schedules.go:64` | Select the schedules first. | Confirmed |
| R32 | Each Sentinel report writes the rows of all running applications, also without a change. | `internal/containerstatus/report.go:365` | Write only the differences. | Confirmed |
| R33 | The API lists of backup and task executions have no default limit. | `api/databases/backup_executions.go`, `api/tasks/show.go:124` | Decide on a limit, because it changes the API. | Confirmed |
| R34 | The tasks page loads the full output of the last run of each task. | `web/tasks/tasks.go:91` | Select the columns. | Confirmed |
| R35 | The search for the last run of a cron expression goes back minute by minute: 2 ms for a monthly one, 70 ms for 29 February. | `internal/schedule/cron.go:278` | Low priority. Go back by day or month. | Confirmed |

## Risks without a fix or proof

| ID | Finding | Location | Next step | State |
| --- | --- | --- | --- | --- |
| N5 | A database on the default Docker network of the development VM cannot reach the MinIO of the development stack. Probably both networks use the same address range. On a network of its own, a backup to S3 works. | `app/Actions/Development/StartDevelopmentQemuVm.php` | Give Docker in the VM another address range. | Confirmed |
| N7 | The main deployment reads the additional servers, and then queues one deployment for each of them. When a user removes a server between these steps, its deployment can still start. Nobody saw this happen. | `internal/deploy/servers.go:265` | Read the server again in the transaction that queues the deployment. | Confirmed in the code |
| N8 | The shared limit of 256 MiB for large requests covers the webhooks and the pages, but not API requests with a token. | `internal/memorybudget`, `internal/apiwrite` | Use the limit there too. | Confirmed |
| T1 | No upgrade test in a VM is known since Go has one program and new migrations (`eb122b3b1d`). | `scripts/upgrade-test` | Run `run go`, `rollback` and the restart checks on the commit that you want to release. | Confirmed |
| T2 | The packages with shared rules have no Go tests of their own. Comparisons cover parts of them. | `internal/{lifecycle,additionalservers,createapplication,backupschedules,destinations,databases}` | Test the refusals before the comparisons go away. | Confirmed |
| T3 | The SQL check skips statements that the code builds at run time, 434 on 2026-12-28. | `internal/sqlcheck` | Find the statements with a variable table or column first. | Confirmed |
| T4 | About 290 direct `UPDATE` and `DELETE` statements skip the hooks, the audit events and the soft delete. Many are intended, but nobody reviewed them. | `backend/` | Review them for each table. | Reported |
| T5 | Some short reads take no row lock since the typed models. | `web/servers`, `internal/jobs` | Test parallel requests. | Reported |
| T6 | The terminal and the live updates were not tested in a browser since Go has one program. | `coolify start` | Test them in the VM of T1. | Reported |
| T7 | The Go tests are slow. With the race detector, `TestNodesTakeTheJobsOfAKilledNode` takes 63 of about 80 seconds. | `internal/live` | Make the time limits of the test shorter. | Reported |
| T8 | The load test did not cover Git clones, Railpack and remote servers. | Test VM | Repeat it with these cases. | Reported |
| T9 | One case of `deployments_source` failed because of a different `updated_at`. | `tests/Support/LaravelGoWeb/pages/` | Run it again together with P1. | Reported |
| T10 | The comparisons with PHP did not run for the commits `4be020ee57` to `2f3ca6d010` (metrics, imports, backups, locks, limits). | `scripts/test-laravel-go*` | Run them together with P1. | Confirmed |
| T11 | The reliability fixes of 2026-12-29 were tested by hand on a development instance, but have no regression tests. | `internal/{live,stopping,databaseops,outbound,realtime}` | Add tests before the next release. | Confirmed |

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
| C7 | Three long functions each do several tasks. | `web/domains/domains.go:608`, `internal/containerstatus/report.go:93`, `web/dashboard/backups.go:353` | Split each one at its next change. | Reported |
| R36 | The mode that gives work back to PHP exists only for the comparisons, with 20 checks and several flags. | `internal/nophp` | Remove it when the comparisons go away. | Reported |
| R37 | About 20 functions select the error text for users, so a new error type can become a `500`. | `internal/webaction/errors.go:48`, `web/resourcepage/answers.go` | Use one method on the errors. | Reported |
| R38 | Many loops over rows do the work of existing helpers. | `internal/lifecycle/lifecycle.go:195` | Use `apiwrite.Column` and the models. | Reported |
| R39 | Some small helpers have 2 to 4 copies, for example `csvCell`, `formatBytes` and `auditURL`. | `handlers/`, `internal/` | Keep one copy of each. | Reported |
| R40 | The number and boolean rules of PHP have several copies, and some differ. | `internal/sentinelreport/usage.go:61` | Use one function for each rule. | Reported |
| R41 | The API finds the place of a new resource in three copies, with different errors. | `api/{applications,databases,services}` | Share the search. | Reported |
| R42 | `Service.Cache()` hides the type of the cache, so callers convert it, and some ignore a failure. | `internal/apiwrite/lock.go:17` | Return the real type. | Reported |
| R43 | Two `Toast` functions look the same, but only one escapes HTML in Go. The browser cleans the text of both. | `web/resourcepage/answers.go:53`, `internal/webshell/toast.go:41` | Escape by default. | Confirmed |
| R44 | The push part of the manual webhooks has three copies. | `handlers/webhooks/{github,gitea,gitlab}.go` | Use one method. | Reported |
| R45 | Small cleanup: exported wrappers around one function, two forms of `errors.As`, and date formats. | `internal/compose/keys.go:11` | Mostly automatic. | Reported |
| R46 | Old text in a README, which says that the Go worker is off by default, and about 3 unused functions. | `internal/live/README.md:3` | Correct and delete them. | Reported |

## Structure of the Svelte interface

Paths are in `resources/js/inertia/`.

| ID | Finding | Location | Fix | State |
| --- | --- | --- | --- | --- |
| C6 | `running:unhealthy` is green in the resource table and a warning on the canvas. | `pages/Project/Resources.svelte:128`, `../environment-canvas.js:576` | Send the label and the tone from Go. | Confirmed |

## Leave these alone

The review checked these and found no reason to change them:

- `internal/apiwrite` has a wide scope, but its records, units and hooks need each other. A split or a new name changes about 850 files and no behavior.
- PHP class names on the queue stay, because an installation can go back to PHP.
- `php.Array` and `phpvalue.Map` have different keys, and the three JSON decoders have different number handling.
- `Call.Find` and `resourcepage.ByUUID` have different access rules.
