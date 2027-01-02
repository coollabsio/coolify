# AGENTS.md

This file provides guidance to agentic coding tools when working with code in this repository.

## Project Overview

Coolify is an open-source, self-hostable PaaS (alternative to Heroku/Netlify/Vercel). It manages servers, applications, databases, and services via SSH. Built with Laravel 12 (using Laravel 10 file structure), Livewire 3, and Tailwind CSS v4.

## PHP to Go migration (IMPORTANT)

PHP is the production runtime and the reference for existing behavior. Keep PHP ready for production. Go can replace PHP only after we verify full behavioral parity and release readiness. Never switch production to Go without explicit approval.

### Rules for every change

Before you edit, identify the affected behavior in PHP and Go. For backend tasks, use the [implementation map and test guide](docs/runtime-parity.md) and follow the Go port instructions below.

- Implement new backend features in both runtimes.
- Check every bug and security fix in both runtimes. Check equivalent authorization and validation paths. Fix every affected implementation.
- Keep database changes compatible with both runtimes. For the same request to a shared API endpoint, both must accept or reject the same inputs and return the same status, headers and body.
- Prefer Svelte for new UI work. Shared Svelte pages must work with both runtimes. Check [documented runtime exceptions](docs/runtime-parity.md#implementation-map) before you change a runtime-specific page. Classic Livewire UI changes can stay in PHP.
- A Go parity fix can stay in Go. Infrastructure changes specific to one runtime can stay in that runtime.
- Avoid unnecessary PHP-only abstractions and refactors. Do not introduce new differences, copy a known PHP bug into Go, or change PHP behavior solely to match Go.
- Report missing implementations and any work outside your permitted files. Never silently skip an affected runtime.

Prefer shared behavioral tests that can run against either runtime. Preserve golden tests and API contracts. Add regression coverage for each affected runtime and run scoped tests for each changed implementation. Always ask before running the [Laravel Go compatibility checks](#laravel-go-compatibility-checks).

### Required parity report

Include a **Runtime parity** section in the final report for every backend task, including changes to only one runtime. Include it for changes to shared Svelte behavior too.

| Area | What to report |
|---|---|
| PHP | Impact and changes, or why no change was needed. |
| Go | Impact and changes, or why no change was needed. Include the Go file and result from the Go port check when applicable. |
| Database | Schema and data compatibility, or no database change. |
| Shared behavior | What matches, any remaining gaps or missing implementations, and what you could not verify. |
| Tests | Separate PHP and Go results. Identify shared tests, skipped checks and reasons. |

## Design Reference

For UI/UX design specifications, principles, and visual standards, consult the local [`DESIGN.md`](DESIGN.md). It is the source of truth for frontend design work in this repository.

## Development Environment

Docker Compose-based dev setup with services: coolify (app, which also runs Reverb WebSockets and the terminal server), postgres, redis, vite, testing-host, mailpit, minio.

```bash
# One dev instance per git branch (containers, volumes, VMs named after the branch)
./scripts/dev start [qemu-profile]           # localhost VM: KVM (Linux, /dev/kvm + root/sudo) or Lima (macOS, limactl), else testing-host
./scripts/dev start:go [qemu-profile]        # the same, but Go serves the instance instead of PHP (also run:go)
./scripts/dev start:go:sqlite [qemu-profile] # Go with SQLite, without PostgreSQL and Redis (also run:go:sqlite)
./scripts/dev stop                           # stop containers and VMs; data is kept for the next start
./scripts/dev run                            # start + follow logs, stop on exit (Jean run script)
./scripts/dev urls                           # all instances, URLs, ports, and checkouts
./scripts/dev exec php artisan migrate       # run a command in this branch's Coolify container
./scripts/dev destroy <name>                 # delete containers, volumes, VMs, and the port slot
./scripts/dev teardown                       # destroy this worktree's instance (Jean teardown before worktree deletion)
# Compose: docker-compose.dev-multi.yml  Env + slots: <main checkout>/.dev-instances/ (gitignored)

# Legacy fixed-name stack (not used by scripts/dev)
docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d
```

PHP serves the instance by default. With `./scripts/dev start:go` or `run:go`, Go serves it, without PHP-FPM, Horizon and Reverb (`docker-compose.dev-go.yml`, `docker/development/go/start.sh`). A change in `backend/` builds the program again and restarts the server and the worker; a failed build shows its error in `./scripts/dev logs` and keeps the old program. The worker ends its running jobs first. Svelte pages come from the Vite dev server. PHP still creates and seeds the database, and `./scripts/dev exec php artisan` works. The Classic interface needs PHP. Both runtimes use the same data, and `start` or `start:go` changes the runtime of an instance that runs already.

With `./scripts/dev start:go:sqlite` or `run:go:sqlite`, Go serves the instance with SQLite, and no PostgreSQL or Redis container runs (`docker-compose.dev-sqlite.yml`). The volume `sqlite_data` has the files. Go creates the schema, and the PHP seeders add the same development data. This data is separate from the PostgreSQL data, and each start command uses its own database again. `php artisan` works for seeds and reads, but it has no queue there and cannot write to `activity_log`.

The main checkout serves its branch at `localhost:8000` (Reverb `6001`, terminal `6002`, db `5432`, redis `6379`, vite `5173`). Worktrees get a port block at `20000 + slot*10` (app `+0`, Reverb `+1`, terminal `+2`, db `+3`, redis `+4`, vite `+5`). Each instance has its own libvirt network `coolify-dev-<slot>` (`10.221.<slot>.0/24`) and VMs `coolify-dev-<branch>--<profile>`; VMs are reused, use `php artisan dev:qemu <profile> --fresh` to rebuild one. On macOS with Lima >= 2.0 (`brew install lima`), the localhost VM is the Lima instance `coolify-dev-<slot>-<profile>` (same profiles, users, and SSH key); Coolify reaches it through Lima's forwarded SSH port on `host.docker.internal`, and only guest ports 80/443 are forwarded to the Mac. Rebuild it with `limactl delete -f <vm>`. Force it with `COOLIFY_DEV_SERVER_BACKEND=lima`. To pass the host NVIDIA GPU through to the KVM localhost VM (`ubuntu-root` only), start with `COOLIFY_DEV_GPU=1 ./scripts/dev start` (or `php artisan dev:qemu ubuntu-root --as-localhost --gpu`). This attaches every PCI function of the GPU, gives the VM 4 GiB, stops `nvidia-persistenced` on the host, and installs the NVIDIA driver and container toolkit in the VM. The host cannot use the GPU while the VM runs. Remove it with `--fresh` without `--gpu`. If `APP_URL` in `.env` is a `*.ts.net` host, the browser ports are published with `tailscale serve`. Set `COOLIFY_DEV_INSTANCE=<name>` to run another instance from the same checkout.

## Testing the Self-Hosted Upgrade Process

### Run a released or published version in a VM

`scripts/test-vm` installs Coolify from the published installer in a local VM, for manual tests of a release, a PR image, the Go image, or an upgrade between them. It needs Linux x86-64 with KVM. VMs have names, their own ports, and can run at the same time. They belong to the computer, not to the checkout, so destroy only a VM that you created.

```bash
scripts/test-vm create php --version 4.7.13   # prints the address, the sign-in and the SSH command
scripts/test-vm create go --image go          # latest, main, nightly, pr-<number>, go or go-<commit>
scripts/test-vm snapshot php                  # before an upgrade: old versions cannot use a new database
scripts/test-vm upgrade php go
scripts/test-vm restore php
scripts/test-vm list
scripts/test-vm destroy php
```

The ports open on `127.0.0.1`, or on the Tailscale address with `create --tailscale`. Run `scripts/test-vm` for all commands and environment variables.

### Test a branch or published PR in a disposable VM

Use `scripts/upgrade-test` from the repository root on Linux x86-64 with KVM. Read [the upgrade test guide](docs/upgrade-test.md) for dependencies, disk space and browser setup. The VM has internet access. Use only synthetic data. For an offline migration test with a real backup, use `scripts/restore-backup-vm.sh`.

**Local mode tests committed HEAD.** Check `git status --short` and `git rev-parse HEAD` first. The build excludes uncommitted changes.

```bash
scripts/upgrade-test create    # Install the current stable release in a new Ubuntu VM
scripts/upgrade-test seed      # Create test data and deploy Nginx
scripts/upgrade-test snapshot  # Save the stable installation for repeat runs
scripts/upgrade-test run local # Build or reuse the production image, upgrade and verify
```

For the image without PHP, replace the last command with `scripts/upgrade-test run go`. After it passes, run `scripts/upgrade-test rollback` to test the PHP image from the same revision against the upgraded database. Both commands verify the installation after a VM restart.

For a published PR image, replace the last command with `scripts/upgrade-test run pr-12345` using the actual PR number. Local mode checks the Git revision. PR mode checks the tag, which can change.

Wait for the command to exit successfully. It checks migrations, container health, Nginx continuity, saved data, team access records, API access, redeployment and a VM restart. Chromium signs in and opens the project list in Classic, Svelte and Classic again.

- Use `scripts/upgrade-test verify` to repeat the checks and redeploy Nginx, or `scripts/upgrade-test restart` to repeat the restart checks.
- Before another upgrade, run `scripts/upgrade-test reset`. This discards changes since the snapshot and verifies the stable installation.
- When finished, run `scripts/upgrade-test destroy` to delete the VM, snapshot and generated credentials. Keep credentials out of reports.

### Test the update button

The VM tool calls the published shell updater directly. To test release discovery, the **Upgrade** button or the backup that the UI starts, use the following procedure inside a disposable self-hosted installation, for example a VM of `scripts/test-vm`. Never run these commands on the development host.

1. Install the source version with the upgrade script:

   ```bash
   bash scripts/upgrade.sh sha-6492d081362c009519481ac70e50873e39ba1861
   ```

2. Set the current Coolify version and rebuild the cached configuration:

   ```bash
   docker exec -e COOLIFY_VERSION=4.3.0 coolify php artisan config:cache
   ```

3. In the Coolify UI, click **Check for Updates**.
4. Confirm that an upgrade is available, then click **Upgrade** and verify that the upgrade completes successfully.

## Tests
important: do SCOPED Unit tests by default!

## Laravel Go compatibility checks
IMPORTANT: always ask before you do this. 

- Use `scripts/test-laravel-go` for the isolated PostgreSQL and Redis comparisons, including API writes and synthetic jobs. Run `scripts/test-laravel-go-extended resources` for the resource list alone.
- With this branch running in Jean, use `scripts/seed-laravel-go-dev --all` to [seed persistent development fixtures and check Go reads](scripts/laravel-go-dev-support/README.md). The script removes its temporary tokens. Keep write tests on disposable databases.
- Check [route and job coverage](docs/laravel-go-roadmap.md#pilot-status) with `(cd backend && go test -v -count=1 -run '^(TestRouteInventory|TestWebRouteInventory|TestLiveJobCoverage)$' ./bootstrap/... ./cmd/coolify)`. Keep production requests and live jobs on PHP.

## Common Commands

```bash
# Tests (Pest 4)
php artisan test --compact                          # all tests
php artisan test --compact --filter=testName         # single test
php artisan test --compact tests/Feature/SomeTest.php  # specific file
node --test resources/js/*.test.js                   # JavaScript unit tests
scripts/test-ratchet                                # CI check: Feature + Unit + Golden; fails on a failure not in tests/known-failures.txt or a listed test that passes (--help)

# Code formatting (Pint, Laravel preset)
vendor/bin/pint --dirty --format agent              # format changed files

# Frontend
aube run dev                    # vite dev server
aube run build                  # production build
```

## Writing tests

A test states behavior that a user, an API client, or a server can observe. Coolify can move to another stack later. After such a move, a test of behavior at these boundaries can still run, because its HTTP calls and its data files do not depend on PHP. A test of PHP internals is deleted together with the PHP code. These rules take precedence over the `testing-best-practices` skill where the two differ.

### Test the change at its outer boundary

| Change | Test through | Assert |
| --- | --- | --- |
| REST API (`/api/v1`) | An HTTP request with a real token (`withToken()` or a `Bearer` header) | The status, the JSON fields, and the state read back. Also 401 without a token, 403 for a missing ability, 404 for a resource of another team, and the 422 error body |
| Inbound webhook | An HTTP request with a realistic payload and its signature headers | The queued deployment or preview. Also the rejection of a wrong signature |
| Commands or files that Coolify sends to a server | `fakeRemoteProcesses()` in `tests/Support/RemoteProcessTestHelpers.php` | The commands in order and the full content of each written file. A substring check misses a changed flag or a doubled command. Add a case with a non-root user |
| A whole server operation (golden) | A fixture in `tests/Fixtures/golden/<area>/<case>.yaml` (state in API field names, fixed ids, time and versions, scripted server replies), run by `tests/Golden/<Area>GoldenTest.php`. Operations: `database.start`, and `application.deploy` (runs the real deployment job). The format is in the docblock of `tests/Golden/Support/GoldenHarness.php` | The whole transcript in `expected/<case>.yaml`: the calls in order, every written file (`helper:<path>` for a file in the deployment helper container), the HTTP calls, and the error. Add a non-root variant. Accept an intended change with `UPDATE_GOLDEN_SNAPSHOTS=1` and review the diff. Compare a code change with `scripts/snapshot-diff golden` |
| Compose parser | A case in `service-reference.yaml` or `application-reference.yaml` | The golden output (see [Testing the Service Parser](#testing-the-service-parser)) |
| Livewire action | `Livewire::test()` | The result that stays after the request: database state, a dispatched job or event, a redirect, or an authorization error. `assertSet()` alone and HTML checks do not count |
| Authorization | A row for each actor in `tests/Fixtures/authz/matrix.yaml` (run by `tests/Feature/AuthorizationMatrixTest.php`). Add the rows when you add a protected API route, page, or UI action. A UI action without a route gets a key in the adapter of the runner | The result for each actor: `allow`, `403`, `404`, or `login`. Derive it from the access rules at the top of the file, not from a run. Also add a test through the real route or action for a rule that the matrix cannot show (see [Authorization](#authorization)) |
| JavaScript logic | A `node:test` file next to the module in `resources/js/` | The return values and the calls to browser APIs |
| Behavior that needs a real page | A browser test in `tests/v4/Browser` | What the user sees, found by role, label, or `name` attribute |
| Behavior that another stack must keep (an API contract or a user journey) | A Playwright spec in `e2e/api/` or `e2e/ui/` against a running instance (`BASE_URL=... ROOT_USER_EMAIL=... ROOT_USER_PASSWORD=... npx playwright test` in `e2e/`) | The status and the body, which the `api` fixture checks against `openapi.yaml`, and the state read back through `/api/v1`. Or what the browser shows, found by role and label through the helper of the screen in `e2e/ui/pages/`. Create data through `/api/v1` with the `name()` prefix. No SQL, artisan, or PHP. A journey that needs a server uses the SSH target of `e2e/ssh-target.sh` (`SSH_TARGET_*`), and skips without it |
| Pure function or validation rule | A Pest dataset | The output for each input |
| A project-wide rule over every model or file | A guard test that scans the files, for example `tests/Unit/StackCoupledTestsGuardTest.php` | No violation. A list of older exceptions, such as `tests/stack-coupled-tests.txt`, can only get shorter: the guard also fails for a listed file that is fixed |

### Do not write these tests

- A test that reads a source file under `app/`, `bootstrap/`, `resources/views/`, or `routes/` and matches its text.
- A test that calls a private or protected member through reflection (`ReflectionMethod`, `setAccessible`). Use the public entry point, for example `handle()` of a job.
- A test that asserts only that a mock or fake was called and checks no result.
- A test of markup, CSS classes, static text, or an HTML snapshot.
- A test of a constant, a config value, or a framework feature.
- A test that pins the text of a service template. `ServiceParserReferenceTest` parses every template.
- A test that gets its expected value from the code under test.

A guard test that checks a project-wide rule over every model or file is allowed, for example `tests/Unit/ServerTransfer/ServerTransferCoverageTest.php`. Keep it free of false positives.

`tests/Unit/StackCoupledTestsGuardTest.php` fails when a test file reads a file under `app/`, `bootstrap/`, `resources/views/`, or `routes/`, or calls a private member of an App class through reflection. Do not add a line to `tests/stack-coupled-tests.txt`. Remove the line of a file that you fix.

### Prove that each test catches a defect

1. Write the test.
2. Break the code under test once. For example, change a value or remove a check.
3. Run the test, and see it fail.
4. Restore the code, and see the test pass.

- Derive the expected value from the requirement, the issue, or a fixture file.
- For a bug fix, write the test first. It must fail for the reason that the report gives.
- Name the test after the behavior, for example `member cannot stop an application of another team`.

### Keep test data in data files

- Use a Pest dataset for a table of inputs and expected outputs.
- When a table has many cases or large outputs, put the cases in YAML or JSON files under `tests/Fixtures/`, as `tests/Fixtures/parser/` does. Data files can move to another stack. PHP test code cannot.

### Keep tests stable

- Fix the time with `$this->travelTo()`. Fix the UUIDs and passwords that appear in the output.
- Do not call `sleep()`.
- Create all data in the test. Do not depend on the order of tests.
- Do not connect to a real server. `tests/TestCase.php` refuses each SSH or SCP command that `Process::fake()` does not match, and each HTTP request that `Http::fake()` does not match. A test also fails when the code catches that error. Use `fakeRemoteProcesses()` or `Http::fake()`. A stub `ssh` in a directory under `sys_get_temp_dir()` on `PATH` can run commands locally. For a local test server, call `Http::allowStrayRequests(["http://{$address}/*"])`. The URL rules (`SafeWebhookUrl` and its subclasses) send no DNS queries in tests: each host name resolves to `93.184.216.34`, and names under `.invalid`, `.test`, and `.example` do not resolve. For other answers, give the rule a resolver or call `SafeWebhookUrl::resolveHostsUsing()`.
- The suite runs on SQLite, and production runs on Postgres. Read the SQLite and Postgres items in `.ai/lessons.md` before you write a query, a cast, or a boolean check.
- The CI job `PHP tests (PostgreSQL)` (`.github/workflows/tests-pgsql.yaml`) runs the suite on Postgres 15 and checks it against `tests/known-failures-pgsql.txt`. To run a test on Postgres, start `docker run -d --name coolify-test-pgsql -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=coolify_testing -p 127.0.0.1:5432:5432 postgres:15`, then run `php artisan test -c phpunit.pgsql.xml --compact <file>` (set `DB_PORT` for another port). The test database is `coolify_testing`. Each test that refreshes the database starts with fresh id sequences there, as on SQLite (`restartIdSequences()` in `tests/Pest.php`). When you fix a listed test, remove its line. The parser test writes the gitignored template expected files on its first run, so delete `tests/Fixtures/parser/expected/templates` when you switch between SQLite and Postgres in one checkout.

### When an existing test fails

1. Find the commit that changed the behavior, with `git log` or `git bisect`.
2. If the change was intended, update the test to the new requirement.
3. If the change was not intended, fix the code and keep the test.
4. Do not copy the new actual value into the expected value if you do not know why it changed.
5. If the failing test is one of the kinds in [Do not write these tests](#do-not-write-these-tests), report it and propose to delete it. Do not delete it without approval.

## Testing the Service Parser

`tests/Feature/ServiceParserReferenceTest.php` is a golden test for both compose parsers (`serviceParser` with `updateCompose`, and `applicationParser`) and the proxy label and magic-variable helpers. It parses `tests/Fixtures/parser/service-reference.yaml` and `application-reference.yaml` (one service per parser feature, with setting variations and error fixtures) and every template in `templates/compose`, then compares the output with `tests/Fixtures/parser/expected/`. Only the reference expected files are committed. Template expected files are gitignored, so CI checks only that each template parses.

```bash
./scripts/snapshot-diff parser save       # before a parser change: save the output of all cases (~90 s)
./scripts/snapshot-diff parser baseline   # after the change: one line per changed case, full diff in storage/framework/testing/parser-snapshot-diff.diff
php artisan test --compact tests/Feature/ServiceParserReferenceTest.php    # before you commit
UPDATE_PARSER_SNAPSHOTS=1 php artisan test --compact tests/Feature/ServiceParserReferenceTest.php   # accept an intended change, then review git diff tests/Fixtures/parser/
```

- A refactor must give "No differences". For an intended change, check every changed line in the diff file.
- When you add a parser feature, add a small service that uses it to `service-reference.yaml` or `application-reference.yaml` and regenerate the expected files.
- `./scripts/snapshot-diff parser <git-ref>` compares with a commit instead of a saved baseline.
- It covers only the latest compose parsing version. Older parsing versions are not covered.

## Browser Tests (Pest Browser Plugin)

Uses `pestphp/pest-plugin-browser` (Playwright). Browser tests go in `tests/v4/Browser/`.

```bash
# Run all browser tests
php artisan test --compact tests/v4/Browser/

# Run a specific browser test file
php artisan test --compact tests/v4/Browser/LoginTest.php

# Run a specific test by name
php artisan test --compact --filter='can login with valid credentials'
```

### Writing Browser Tests

- Place new tests in `tests/v4/Browser/`.
- Use `RefreshDatabase` and seed required data (at minimum `InstanceSettings::create(['id' => 0])`) in `beforeEach`.
- Key API: `visit()`, `fill(field, value)`, `click(text)`, `assertSee()`, `assertDontSee()`, `assertPathIs()`, `screenshot()`.
- Always call `screenshot()` at the end of each test for debugging.
- For authenticated tests, create a helper function that logs in via the UI:

```php
function loginAsRoot(): mixed
{
    return visit('/login')
        ->fill('email', 'test@example.com')
        ->fill('password', 'password')
        ->click('Login');
}
```

- See `tests/v4/Browser/LoginTest.php`, `tests/v4/Browser/DashboardTest.php`, and `tests/v4/Browser/RegistrationTest.php` for conventions.

### How Browser Tests Actually Run (no Docker, no display needed)

`visit()` does NOT hit the dev app on `localhost:8000`. Instead the Pest Browser Plugin:

1. Starts a local Playwright server (`node node_modules/.bin/playwright run-server`) and launches a **headless Chromium** from `~/.cache/ms-playwright` (install once with `aube install && aube exec playwright install chromium`).
2. Boots an **in-process amphp HTTP server** on a random port that serves the Laravel app from the test process itself.

Because the "server" and the test share one PHP process, they share the phpunit env (sqlite `:memory:`, array cache) — so `config()->set(...)`, model writes, and `Cache` calls in the test are visible to browser-issued requests, and `RefreshDatabase` never touches the dev Postgres.

`->screenshot(filename: '...')` writes real PNGs to `tests/Browser/Screenshots/` — read them to visually verify UI state (toasts, modals, stray elements).

### Browser Test Gotchas

- **`Class "Redis" not found` thrown by the HTTP server**: host PHP has no phpredis, and the maintenance-mode store is hard-wired to redis (`config/app.php` → `'maintenance' => ['store' => 'redis']`). Add `config()->set('app.maintenance.store', 'array');` in `beforeEach`.
- **Every path redirects to onboarding** for a fresh user (`DecideWhatToDoWithUser` + `showBoarding()`). Finish boarding before navigating: `Team::query()->update(['show_boarding' => false]); Cache::flush();` — the `Cache::flush()` is required because `User::currentTeam()` caches the Team for an hour and the in-process server shares that cache.
- **`->navigate('/path')` races form-submit redirects.** After `->click('Login')`, assert something on the destination page (e.g. `->assertSee('Welcome to Coolify')`) before calling `navigate()`.
- **Failure messages print the *initial* `visit()` URL**, not the current URL. Read the auto-saved screenshot in `tests/Browser/Screenshots/` to see where the browser actually ended up.
- **Runs hang forever**: stale Playwright servers from a previously killed run. Fix: `pkill -f "playwright run-server"` and rerun. Healthy runs take seconds.
- **Guest pages miss `DOMPurify`** (`public/js/purify.min.js` loads only `@auth` in `layouts/base.blade.php`), so toast descriptions fail on unauthenticated pages — log in first for toast-related assertions.
- Layouts that call `@livewireScripts` manually must also call `@livewireStyles`, otherwise Livewire's asset auto-injection is disabled and `[wire\:loading]`/`[x-cloak]` elements render visible.
- Run browser test files in their own `php artisan test` invocation — combining them with non-browser test paths in one command can hang the runner.

## Architecture

### Backend Structure (app/)
- **Actions/** — Domain actions organized by area (Application, Database, Docker, Proxy, Server, Service, Shared, Stripe, User, CoolifyTask, Fortify). Uses `lorisleiva/laravel-actions` with `AsAction` trait — actions can be called as objects, dispatched as jobs, or used as controllers.
- **Livewire/** — All UI components (Livewire 3). Pages organized by domain: Server, Project, Settings, Security, Notifications, Terminal, Subscription, SharedVariables. This is the primary UI layer — no traditional Blade controllers. Components listen to private team channels for real-time status updates via Laravel Reverb.
- **Jobs/** — Queue jobs for deployments (`ApplicationDeploymentJob`), backups, Docker cleanup, server management, proxy configuration. Uses Redis queue with Horizon for monitoring.
- **Models/** — Eloquent models extending `BaseModel` which provides auto-CUID2 UUID generation. Key models: `Server`, `Application`, `Service`, `Project`, `Environment`, `Team`, plus standalone database models (`StandalonePostgresql`, `StandaloneMysql`, etc.). Common traits: `HasConfiguration`, `HasMetrics`, `HasSafeStringAttribute`, `ClearsGlobalSearchCache`.
- **Services/** — Business logic services (ConfigurationGenerator, DockerImageParser, ContainerStatusAggregator, HetznerService, etc.). Use Services for complex orchestration; use Actions for single-purpose domain operations.
- **Helpers/** — Global helpers loaded via `bootstrap/includeHelpers.php` from `bootstrap/helpers/` — organized into `shared.php`, `constants.php`, `versions.php`, `subscriptions.php`, `domains.php`, `docker.php`, `services.php`, `github.php`, `proxy.php`, `notifications.php`.
- **Data/** — Spatie Laravel Data DTOs (e.g., `ServerMetadata`).
- **Enums/** — PHP enums (TitleCase keys). Key enums: `ProcessStatus`, `Role` (MEMBER/ADMIN/OWNER with rank comparison), `BuildPackTypes`, `ProxyTypes`, `ContainerStatusTypes`.
- **Rules/** — Custom validation rules (`ValidGitRepositoryUrl`, `ValidServerIp`, `ValidHostname`, `DockerImageFormat`, etc.).

### API Layer
- REST API at `/api/v1/` with OpenAPI 3.0 attributes (`use OpenApi\Attributes as OA`) for auto-generated docs
- Authentication via Laravel Sanctum with custom `ApiAbility` middleware for token abilities (read, write, deploy)
- `ApiSensitiveData` middleware masks sensitive fields (IDs, credentials) in responses
- API controllers in `app/Http/Controllers/Api/` use inline `Validator` (not Form Request classes)
- Response serialization via `serializeApiResponse()` helper

### One rule for the UI and the API

A feature that the Livewire UI, the Svelte UI, and the REST API offer must check and do the same in each of them. The MCP tools call the REST API.

- Put the validation rules, the checks, and the work in one place: an action in `app/Actions/`, a rule in `app/Rules/` or `app/Support/`, or a method of the model. The Livewire component, the Svelte controller (`app/Http/Controllers/Web/`), and the API controller call it and only change the format of the input and the answer. For example, `SetServerPrivateKey` and `Service::startUnavailableReason()`.
- When you add or change a check, a default value, or a side effect (stop a container, write labels, delete DNS records) in one of them, search for the same operation in the others and change all of them.
- Use the same policy ability in each of them. An API action that runs commands on a server also needs a token with the `deploy` ability.
- The API returns the errors of the UI as JSON: 422 with the field name, or a plain-text `message`. When an operation succeeds but leaves something behind, return `warnings`. Never ignore a field or a failure.
- A new check must not refuse a stored value that a client sends again without a change.
- A deliberate difference, such as a choice in a UI dialog, is an optional API field. Its default keeps the behavior of existing clients. Describe it in the OpenAPI attributes and in the MCP tool.
- Test the rule through the API and through the UI action (see [Writing tests](#writing-tests)).

### Authorization
- Policy-based authorization with ~15 model-to-policy mappings in `AuthServiceProvider`
- Custom gates: `createAnyResource`, `canAccessTerminal`
- Role hierarchy: `Role::MEMBER` (1) < `Role::ADMIN` (2) < `Role::OWNER` (3) with `lt()`/`gt()` comparison methods
- Multi-tenancy via Teams — team auto-initializes notification settings on creation
- Authorize every server-side read and mutation where access can vary by user, role, team, or resource. Use policies, gates, or `$this->authorize(...)`; never rely on hidden Blade/Livewire controls such as `@can` for security.
- Scope queries to the current team before returning records. Treat route and model identifiers as untrusted, and prevent users from reading or changing resources owned by another team.
- Use the session team (`currentTeam()`, `Model::ownedByCurrentTeam()`) only to find or open records, for "my team" lists, to create new top-level records, and on team pages. A user can switch teams in another tab while a page stays open, and every user owns a personal team.
- Exception: a GET request to a page with a team-owned record in the route (`project_uuid`, `server_uuid`, `storage_uuid`, and the other parameters in `SwitchToResourceTeam`) first switches the session to the team of that record when the user is a member of it. So a direct link to a record of another team of the user opens the page instead of a 404. Other requests (Livewire updates, POST, and routes without such a parameter, for example the canvas API) do not switch, and a team that the user is not a member of is never switched to.
- Once a component, action, or controller works on a loaded resource, use that resource's team for everything after it:
  - Roles and redaction: use the policy (`$this->authorize('update', $resource)`) or `auth()->user()->isAdminOfTeam($resource->team()->id)`. Never use `isMember()`, `isAdmin()`, or `role()` for resource permissions; they read the role in the session team.
  - Related records the user can pick (S3 storages, keys, servers, sources, tags, tokens): query with `->where('team_id', $resource->team()->id)` and validate submitted IDs against that team.
  - New rows that belong to the resource: set `team_id` from the resource's team, not `currentTeam()->id`.
- Test this with a user who is a member of the resource's team and the owner of another team, with the session switched to the other team after mount.
- Apply authorization consistently across Livewire actions, API and web controllers, actions, downloads, exports, search, event listeners, and any other path that exposes or changes protected data.
- Default to denying access when a policy or ownership relationship is missing or ambiguous. Members must not gain access to administrative, credential, security, billing, or instance-wide data merely because they belong to the team.
- Add authorization regression tests for protected changes. Cover permitted access, member restrictions where applicable, and cross-team access; verify unauthorized reads and writes return `403` or otherwise reveal no protected data.
- Do not add a `TRUSTED_PROXIES` env setting or change `TrustProxies` (it stays `'*'`). This caused problems in supported Coolify deployments. Get the client IP for rate limits, allow-lists, and audit logs only from `client_ip()`. It uses forwarded headers only from the proxies in the `Trusted proxies` instance setting (`Settings` > `Advanced`), or, when that is empty, from loopback and the Docker networks of the Coolify container.

### Security threat model (read before you report or rate a vulnerability)

Before you rate a vulnerability or write an advisory, find the security boundary that the attack crosses. The boundary decides the severity. A finding that crosses no boundary is still a valid finding, but its severity is low. The full scope is in [`SECURITY.md`](SECURITY.md).

- Trusted by design (attacks that need these roles are low severity):
  - A team admin or owner, and an API token with `write` or `root` ability, already has root on every server of that team (terminal, any Compose file with host mounts, scheduled commands, all team secrets).
  - An instance admin (admin or owner of the root team) already controls the Coolify instance and its host.
  - A member with write access on a resource (an access grant) already has root on the server of that resource. In the root team, this includes the Coolify host when the resource runs on localhost.
  - Repository, Dockerfile, and Compose content that a team admin deploys is trusted for that deployment.
- Real boundaries:
  - No login -> any access.
  - Team member (read-only) -> write, command execution, or secrets in the own team.
  - Member with access grants -> resources, servers, or credentials outside the grants (use `ServerPolicy::placeResource` for servers and `useTeamCredentials` for team credentials).
  - One team -> another team.
  - Team user -> the Coolify container or the Coolify host, when the user is not an instance admin.
  - Token -> more than its abilities allow.
- Do not report the items in "Intended behavior (not a vulnerability)" in `SECURITY.md` (for example, MCP that works while REST API access is disabled). Add a new item there when a report is closed as intended behavior.
- Rate with the real role that the attack needs, not the role that the reporter claims. Read the policy or gate that protects the path. Admin needed means `PR:H`. Use `S:C` only when the impact reaches another team, the Coolify instance, or a server that the attacker does not manage.
- If a path is reachable by a member only because of a different missing authorization check, report that check as the main issue, with high severity. Rate each injection behind it by the role it needs when the check works.
- Always fix low-severity findings (escape shell arguments, validate input, confine paths) when you find them. Do not dismiss them because the attacker is an admin.
- Do not put exploit details, payloads, or unreleased advisory IDs in commits, PR descriptions, code comments, or this file.
- To reply on a security advisory, add a comment. Do not edit the advisory description. Comments API (public preview): `gh api repos/coollabsio/coolify/security-advisories/<GHSA-ID>/comments` lists comments, and `gh api -X POST repos/coollabsio/coolify/security-advisories/<GHSA-ID>/comments -F body=@comment.md` adds one. The API cannot delete comments. `gh api -X PATCH repos/coollabsio/coolify/security-advisories/<GHSA-ID>/comments/<comment-id> -F body=@comment.md` edits one. Advisory comments do not link bare commit SHAs: write `[<short-sha>](https://github.com/coollabsio/coolify/commit/<full-sha>)`.

### Event Broadcasting
- Laravel Reverb WebSocket server for real-time updates (port 6001) and a Node terminal WebSocket server (port 6002), both run inside the `coolify` container as s6 services
- Server-side broadcasts use `PUSHER_BACKEND_HOST`/`PUSHER_BACKEND_PORT` (defaults `127.0.0.1:6001`); `PUSHER_HOST`/`PUSHER_PORT` are browser-facing only
- Status change events: `ApplicationStatusChanged`, `ServiceStatusChanged`, `DatabaseStatusChanged`, `ProxyStatusChanged`
- Livewire components subscribe to private team channels via `getListeners()`

### Key Domain Concepts
- **Server** — A managed host connected via SSH. Has settings, proxy config, and destinations.
- **Application** — A deployed app (from Git or Docker image) with environment variables, previews, deployment queue.
- **Service** — A pre-configured service stack from templates (`templates/service-templates-latest.json`).
- **Standalone Databases** — Individual database instances (Postgres, MySQL, MariaDB, MongoDB, Redis, Clickhouse, KeyDB, Dragonfly, SQLite).
- **Project/Environment** — Organizational hierarchy: Team → Project → Environment → Resources.
- **Proxy** — Traefik reverse proxy managed per server.

### Server transfer (keep it complete)

A server transfer moves a server and every record that belongs to it to another Coolify instance: `ServerTransferExporter` writes the bundle, `ServerTransferImporter` reads it (`app/Services/ServerTransfer/`). `ServerTransferCoverage` records the transfer decision for every model and every column.

- When you add a model, a column, or a relation that belongs to a server or to a resource on a server (application, preview, database, service, volume, environment variable, backup, scheduled task, tag, or setting), decide whether a transfer moves it:
  - **Moved:** export and import it, and add a round-trip assertion to `tests/Unit/ServerTransfer/ServerTransferExporterImporterTest.php`. For a new model, also add it to `ServerTransferCoverage::TRANSFERRED`.
  - **Not moved:** add the model to `ServerTransferCoverage::NOT_TRANSFERRED`, or the column to `NOT_EXPORTED_COLUMNS`, with the reason. If the data is lost for the user, also add an export warning.
- `tests/Unit/ServerTransfer/ServerTransferCoverageTest.php` exports a server with one record of every transferred model. It fails when a model or a column has no decision. When you add a transferred model, add a record of it to the fixture of that test.
- `docs/server-transfer-full-coverage.md` lists what to set up on a source server for a manual transfer test that covers every transferred model and setting. Add new transferred models and settings to it.
- `scripts/transfer-test/` has live end-to-end transfer tests between two dev instances (see its README). Run them after a change to the transfer flow. When you add transferred data that the unit tests cannot prove (remote commands, provider calls, queue behavior), add a check to `extras-e2e.sh`.
- Application, Service, and the standalone databases export their `$fillable` columns, plus hand-written lists for hidden columns. A column that is not fillable is lost unless you add it to those lists.
- Do not copy a foreign key as a raw ID. IDs are different on the target. Link the record by UUID, or leave the column out with a reason.
- Team credentials that a moved record needs (integration tokens, S3 storages, git sources, private keys, cloud provider tokens) move with it.
- When the user must do a step after the transfer (for example, change a webhook URL at GitHub), add an item type to `TransferFinishChecklist`: the "Finish the transfer" list on the server page of the instance that manages the server now. Give it a check where Coolify can verify the step, and a fix where it can do the step. Also add it to the `post_transfer_checklist` of the bundle (`{target_url}` stands for the URL of the target), which the source shows as text.
- On the source, a transferred server (`Server::isTransferredAway()`) is only an archive, because another instance manages the host. Do not run remote commands, cloud provider calls, or DNS provider calls for it, also not when the archive is deleted.

### Instance sentinels (`id = 0`)

Coolify seeds **instance-owned** rows at primary key `0`. That value is a sentinel meaning “this is the Coolify instance itself”, not a normal autoincrement id. Do not migrate, resequence, or “fix” these to a positive id.

| Record | Model / lookup | Meaning |
|---|---|---|
| Root team | `Team::find(0)`, `team_id === 0` | Instance / root team. Cloud billing and many skip-checks exempt `team_id === 0`. |
| Localhost server | `Server::find(0)` / `findOrFail(0)` | The machine running Coolify. Upgrades, instance backups, and docker inspect target this server. |
| Instance settings | `InstanceSettings` with `id = 0` | Singleton settings row. Tests must seed `InstanceSettings::create(['id' => 0])` (or `forceCreate`). |
| Instance Postgres | `StandalonePostgresql` `id = 0`, name `coolify-db` | Coolify’s own database. UI treats `database_id === 0` as the instance DB (e.g. hide delete on backup screens). |
| Local docker dest | `StandaloneDocker` `id = 0` | Destination on the localhost server (`destination_id = 0`). |
| Root user / default GitHub App | seeders | First-install defaults. |

**Do not assign `id = 0` to new or non-instance rows.** In particular, `ScheduledDatabaseBackup` and `ScheduledTask` are ordinary schedules. Legacy installs may still have a `coolify-db` backup at `id = 0`; resolve that backup via the `coolify-db` relation / uuid, not `ScheduledDatabaseBackup::find(0)`.

`0` is a PHP/Eloquent landmine (`empty(0)` is true; keyset pagination `where('id', '>', $cursor)` starting at `0` skips the row). Queries that page by id must include `id = 0` on the first page (no lower bound, or cursor `< 0`). Prefer `chunkById()` over a hand-rolled `id > 0` cursor.

### Frontend
- Livewire 3 components with Alpine.js for client-side interactivity
- Blade templates in `resources/views/livewire/`
- Tailwind CSS v4 with `@tailwindcss/forms` and `@tailwindcss/typography`
- Vite for asset bundling
- Two UIs exist at the same time: Livewire (Blade in `resources/views/livewire/`) and Svelte 5 with Inertia (`resources/js/inertia/`). The user switches between them with the `Livewire · switch` / `Svelte · switch` pill (`?ui=livewire` or `?ui=svelte`). Until the Livewire UI is deleted, make each UI change in both: change the Blade view and the Svelte component, and check both views.

### Laravel 10 Structure (NOT Laravel 11+ slim structure)
- Middleware in `app/Http/Middleware/` — custom middleware includes `CheckForcePasswordReset`, `DecideWhatToDoWithUser`, `ApiAbility`, `ApiSensitiveData`
- Kernels: `app/Http/Kernel.php`, `app/Console/Kernel.php`
- Exception handler: `app/Exceptions/Handler.php`
- Service providers in `app/Providers/`

## Livewire conventions

### Dynamic lists and snapshot errors

When an add, delete, or conversion leaves controls unresponsive and the browser reports `Snapshot missing on Livewire component`, inspect both component keys and refresh events. Stable keys alone may not fix it.

- Give every Livewire component rendered in a loop a stable key based on the record ID, UUID, filename, or another immutable identity. Never include a collection count, `$loop->index`, or a reindexed array position in the key.
- Pass the same stable identity to edit/delete actions. A keyed row can survive reordering while a `wire:ignore` or teleported Alpine modal keeps its original `submitAction`; an action such as `removeItem($index)` then targets a stale position after the first deletion. Resolve the current row server-side from an ID, UUID, or stable row hash instead.
- Do not broadcast one refresh event to both a parent list component and children that the parent may insert, remove, or hide during the same operation. This can queue a child update after its snapshot has been removed from the DOM.
- Split refresh responsibilities into targeted events. Refresh the parent for counts and tab visibility, and refresh an existing child list with a separate event. Use `$this->dispatch('event')->to(Component::class)` instead of a page-wide event when possible.
- Before targeting a child list, confirm that it existed before the mutation, still exists afterward, and is on the active tab. A newly inserted child loads current data during `mount()` and does not need an immediate refresh. A removed or hidden child must not receive one.
- A child that deletes itself should finish its own update, then target only the parent to refresh counts. The parent should not send a refresh back to that child when the list became empty.
- Apply the same pattern to file, directory, conversion, and external reload paths such as Compose edits. One remaining broad event can reproduce the race.
- Add regression tests that assert the scoped event names, assert the old broad event is not dispatched, and verify that keys do not depend on counts or positions. Manually repeat add/delete operations while watching the browser console.

The persistent-storage implementation is the reference pattern: `Project\Service\Storage` handles `storageCountsChanged`, while `Project\Shared\Storages\All` handles `refreshVolumeList`.

## Key Conventions

- Use `php artisan make:*` commands with `--no-interaction` to create files
- Use Eloquent relationships, avoid `DB::` facade — prefer `Model::query()`
- PHP 8.4 (the version in `docker/production/Dockerfile`; the host CLI can be newer, so do not use 8.5-only syntax): constructor property promotion, explicit return types, type hints
- Validation uses inline `Validator` facade in controllers/Livewire components and custom rules in `app/Rules/` — not Form Request classes
- Run `vendor/bin/pint --dirty --format agent` before finalizing changes
- Every change must have tests — write or update tests, then run them. For bug fixes, follow TDD: write a failing test first, then fix the bug (see [Writing tests](#writing-tests) and Test Enforcement below)
- Check sibling files for conventions before creating new files
- Docker Swarm is deprecated. Do not add Swarm features, do not fix Swarm-only bugs unless the user asks, and never recommend it to users. Keep the existing Swarm code working when you change shared code.
- Nixpacks is deprecated. Never recommend it to users (issue replies, docs, UI copy, workarounds). Recommend the Dockerfile build pack, or Railpack where it fits.
- When you add a feature or change one that users can use, also update the REST API (`app/Http/Controllers/Api/`, with its OpenAPI attributes) and the MCP server (tools in `app/Mcp/Tools/`, registered in `app/Mcp/Servers/CoolifyServer.php`, and `backend/internal/mcp/server.json` with a handler in `backend/internal/mcp/` for Go) in the same change. Agentic users must be able to use the feature immediately. A feature that exists only in Go, for example the workers, gets no PHP code: add its web routes to `backend/bootstrap/web/routes.json`, its API routes to `backend/openapi.yaml` and to `docs/laravel-go-api.csv` with the owner `Go`, and its rows in `tests/Fixtures/authz/matrix.yaml` with `runtimes: [go]`. A change that exists only in the browser, such as a display preference, needs no API or MCP change and no note. Write a note in the PR description only when the change belongs in the API or MCP but this PR does not add it, and give the reason.
- When adding remote shell commands, account for servers using non-root SSH users: commands pass through `parseCommandsByLineForSudo()`, so test pipelines, redirects, substitutions, and `sh -c`/`bash -c` scripts with the non-root sudo parser.

## Go port (`laravel-go` branch)

The `laravel-go` branch has a Go port of the PHP backend in `backend/`. PHP is the reference: Go must give the same answers, rows, jobs, and remote commands. Merges of `main` and `next` bring PHP changes to that branch, but nobody ports them to Go automatically. So check Go in the same task for each bug or security fix in PHP, and for each other change of backend behavior.

If the current checkout contains both implementations, inspect the local files, including uncommitted changes. Use local `backend/README.md` and start at step 2. In step 4, fix both affected implementations in this checkout. Keep the regression test and documentation requirements. Only use the separate checkout and merge instructions when the current branch lacks the Go backend.

1. Run `git fetch origin laravel-go`, then search the Go code without a checkout: `git grep -n '<text>' origin/laravel-go -- backend`. Search for the PHP function or class name (Go comments often name the PHP source), the remote command, the error text, the column, or the route. `git show origin/laravel-go:backend/README.md` tells where the code is ("Find the code").
2. Read the Go code and decide if it has the same defect. A search without a result is no proof. Look also at the other callers: the API, the pages, the jobs, and MCP can have separate Go code.
3. Compare with "Intended differences" in `backend/README.md` and with `docs/laravel-go-open-findings.md` on that branch. Go can already have the fix or a different rule on purpose.
4. When Go has the defect, fix it in the checkout of `laravel-go` (`git worktree list` shows it), not in the PHP branch or its PR:
   - Do not switch the branch of the current checkout. If `laravel-go` has no checkout, report the Go fix as open work.
   - Other sessions can work in that checkout. Change and commit only your own files. The rules for commits and pushes stay the same: only when the user asks.
   - Change only the Go part. Do not copy the PHP fix, its tests, or its change file, because the merge brings them.
   - Add a Go regression test next to the code, and run only the affected package: `cd backend && go test ./internal/<package>/...`. Tests that need `TEST_DATABASE_URL` or `TEST_REDIS_URL` are skipped without them, so check that your test ran (`-v`). Ask the user before you run the `scripts/test-laravel-go*` comparisons.
   - Delete the row in "Intended differences" or in the open findings that the fix makes obsolete.
5. Report the result in the final message, with the Go file: `same defect, fixed`, `same defect, open`, `not affected` (with the reason), or `not ported`. For an unreleased security fix, do not put details in public commits or PR descriptions.

Skip this check for changes that Go does not have or that the merge brings completely: Blade and Livewire markup, copy, styling, service templates in `templates/compose`, documentation, CI, and tests.

A change of the Compose parser needs the check always. Go reads the same fixtures in `tests/Fixtures/parser/` (`backend/internal/compose/reference_test.go`), so a changed expected file fails there after the merge until Go has the change. A new fixture case runs in Go only when you also add it to the case list of that file.

## Git Workflow

- Production branch: `main`. It takes fixes only. A new minor or major version gets to `main` as a merge of `next` or a release branch.
- Merge `next` or a release branch into `main` only right before its release, on the same day. To freeze a minor for longer, publish an RC on `next` or cut a `release/v*` branch.
- Development branch: `next`. It takes features and publishes prereleases only.
- Fix PRs target `main`. Feature PRs target `next`.
- Name a branch after its change: `fix/<topic>` or `feat/<topic>`. Name a backport branch after the version that releases it: `fix/<topic>-v4.4.8`.
- Merge `next`, `release/v*` branches, and patch branches (`v4.x`, `v4.4.x`) with a merge commit. Never squash merge them, because their commits then come back as conflicts in each later merge.
- Create `release/v*` and patch branches only when the user asks.

## Change Files

Each change that users of Coolify can see gets a file in `.changes/`, in the same commit as the change. `scripts/release.sh` writes the files into `CHANGELOG.md`, and the release notes come from there.

Write a file with `scripts/change.sh` and its flags:

```bash
scripts/change.sh --type fixed --summary 'Ignored concurrent build limit of build servers' --detail 'Each build counts on the server that runs it'
scripts/change.sh --type changed --breaking --summary 'Required the `delete` ability for every delete through the API'
scripts/change.sh --type security --prerelease --summary 'Updated cloudflared from `2026.12.0` to `2026.12.2`'   # only in the next prerelease
scripts/change.sh --notes   # the entries of the next release
```

- Write one file for each change. When a commit changes something that an unreleased change file describes, edit that file instead of adding a second one.
- A file with a `version:` line was published in that prerelease. Keep the line. When a later change updates what the file says, edit it to the final state, which the stable release lists. Describe the change since the prerelease in a new file with `--prerelease`, which only the next prerelease lists. For example, a version bump changes `from 1.0 to 1.1` to `from 1.0 to 1.2` in the published file, and a new `--prerelease` file says `from 1.1 to 1.2`.
- Never describe again what a released version lists. A fix released on `main` loses its file with the release, and the merge of `main` removes it from `next`. Do not add it back to `next`, also not as a version bump in another file.
- Each item that a release bumps (an image, a package, a tool) has one `from <old> to <new>` line in its notes. In the files that the stable release lists, `<old>` is the version of the last stable release in `CHANGELOG.md`. In a `--prerelease` file, `<old>` is the version of the last prerelease.
- Use `--prerelease` only on `next` and `release/v*`. `main` publishes no prerelease, so a release on `main` leaves such a file out.
- `CHANGELOG.md` on `next` and `release/v*` has the released sections of `main`. A merge of `main` can move the notes under `## [Unreleased]` into the section of the new version. Take the file from `main` then: `git checkout origin/main -- CHANGELOG.md`.
- `scripts/release.sh` stops when the notes repeat a released version bump or bump one item twice, and when `CHANGELOG.md` on `next` has other released sections than `main`.
- Pass `--commit <commit>` only to describe a commit that exists already.
- Pass `--order <number>` only when the user asks to put a change at the top of its section. The lowest number comes first.
- Tests, documentation, refactors, and CI, scripts, or release tooling that users do not see need no file. Use `maintenance` only for a change that matters to people who build or release Coolify.

| Type | For | Next release |
| --- | --- | --- |
| `added` | Something new for users | minor |
| `changed` | Existing behavior that works differently | minor |
| `deprecated` | A feature that is going away | minor |
| `removed` | A feature that is gone | minor |
| `fixed` | A bug that users can see | patch |
| `security` | A closed vulnerability or hardening | patch |
| `maintenance` | A notable change that only maintainers see | patch |

Add `--breaking` when users must act after the upgrade. The entry moves to `Breaking Changes`, and the next release is a major.

The summary reads as one sentence with the heading of its section, never in the imperative of a commit subject:

| Section | The summary | Example |
| --- | --- | --- |
| `Added`, `Changed`, `Deprecated`, `Removed` | What the heading acts on | Added `Automatic cancelling of the older queued webhook deployments` |
| `Fixed` | The bug, not the fix | Fixed `Ignored concurrent build limit of build servers`, not `Apply the concurrent build limit` |
| `Breaking Changes`, `Security`, `Maintenance` | Starts with a verb in the past tense | `Compressed the layers with zstd instead of gzip` |
| A `--detail` under any section | How it works now, in the present tense | `The default is none` |

- Start with a capital letter or a code span, and end without a period. A reason follows after a comma.
- Write for the person who runs Coolify. Name the page, setting, or API field that changes, not the class or the file.
- Link the issues that a change fixes or closes at the end of the summary, for example `([#1234](https://github.com/coollabsio/coolify/issues/1234))`. Do not link pull requests.
- Do not use bold. Put each UI name, such as a page, tab, button, setting, or label, in its own code span, for example `Advanced` > `Deployment`.
- Do not put exploit details, payloads, or unreleased advisory IDs in a change file.

## Releases

[`RELEASE.md`](RELEASE.md) is the source of truth for releases. Read it before you do a release, a backport, or a major version, and before you change `upstream.json`, `scripts/release.sh`, `scripts/plan-version.sh`, `scripts/sync-cdn.sh`, or the release, nightly, pull request, or merge forward workflows.

- Do not edit `CHANGELOG.md`. Describe each change in a change file (see [Change Files](#change-files)).
- A push that changes `release.json` publishes a release.
- NEVER edit `release.json` by hand. `scripts/release.sh` changes it.
- `scripts/plan-version.sh` shows what the current branch releases. `scripts/plan-version.sh --nightly` shows the next nightly.
- `scripts/release.sh` is interactive and makes a signed commit, or an unsigned commit when git cannot sign. Do not run it, push a release commit, or start the release or nightly workflow yourself. Give the user the commands from `RELEASE.md` for the release type:

| Release | Branch | Command |
| --- | --- | --- |
| Alpha, beta, or RC of the next minor or major | `next` | `scripts/release.sh`, then select the stage and the version |
| Prerelease of one minor or major | `release/v4.6`, `release/v5.0` | `scripts/release.sh` |
| Stable patch or minor | `main` | Merge `next` or the release branch with a merge commit when needed, then `scripts/release.sh` |
| Stable major | `main` | Do the steps in "Release a major version" of `RELEASE.md`, then `scripts/release.sh` |
| Backport or hotfix | `v4.4.x` | Merge `fix/<topic>-v4.4.8` with a merge commit, then `scripts/release.sh` |
| Nightly | `next`, or the release branch in progress | Automatic, two times each day |
| Pull request image `pr-<number>` | PR from a branch of this repository | Automatic, on each push |

- `upstream.json` pins the helper, Sentinel, and Traefik versions. A change of `upstream.json` releases nothing. `RELEASE.md` tells how to ship it.
- The helper image is in [coollabsio/coolify-helper](https://github.com/coollabsio/coolify-helper). Change it there, not in this repository. The releases of the helper and Sentinel set their versions on the CDN.

### Image scanning pins

`image_scan.images` in `config/constants.php` pins the Syft, Grype, and regctl images that image scanning runs on managed servers. Each pin has the vendor `repo`, the `version` shown in the UI, the vendor `tag`, and the `digest`. With `'ghcr' => true`, the image also comes from `ghcr.io/<repo>` when `Settings` > `Updates` > `Docker registry` is `ghcr.io`, so the digest must be the same on both registries. regctl uses the `-alpine` tag, because its shell also sets up the scanner storage.

To change a pin:

1. Set the new `version` and `tag`, and copy the digest that the tag gives (`regctl image digest <repo>:<tag>`, or `docker buildx imagetools inspect <repo>:<tag>`).
2. Run `scripts/verify-scanner-images.sh`. It checks that the tag gives the pinned digest on Docker Hub and, for `ghcr` images, on GHCR. For images with a signer in its `SIGNERS` list (today regctl, signed by `github.com/regclient/regclient`), it also checks the cosign keyless signature at the digest. It exits 1 when a check fails. It needs `curl`, `python3`, and `cosign` or Docker.
3. Do not ship a pin that fails. A pin whose image is not on GHCR must not have `'ghcr' => true`.

<laravel-boost-guidelines>
=== foundation rules ===

# Laravel Boost Guidelines

## Foundational Context

This application is a Laravel application running on PHP 8.5. Always use the APIs that match the installed major version of each package — do not assume a version.

Before relying on a package's API, confirm its installed version:
- PHP packages: run `composer show --direct` to list direct dependencies with versions, or `composer show <vendor/package>` for a single package.
- JS packages: check `package.json` for the installed versions.

## Skills Activation

This project has domain-specific skills available in `**/skills/**`. You MUST activate the relevant skill whenever you work in that domain—don't wait until you're stuck.

## Conventions

- You must follow all existing code conventions used in this application. When creating or editing a file, check sibling files for the correct structure, approach, and naming.
- Use descriptive names for variables and methods. For example, `isRegisteredForDiscounts`, not `discount()`.
- Check for existing components to reuse before writing a new one.

## Verification Scripts

- Do not create verification scripts or tinker when tests cover that functionality and prove they work. Unit and feature tests are more important.

## Application Structure & Architecture

- Stick to existing directory structure; don't create new base folders without approval.
- Do not change the application's dependencies without approval.

## Frontend Bundling

- If a frontend change doesn't show in the UI or you get a "Unable to locate file in Vite manifest" error, run `aube run build` or ask the user to run `aube run dev`.

## Documentation Files

- You must only create documentation files if explicitly requested by the user.

=== boost rules ===

# Laravel Boost

## Tools

- Laravel Boost is an MCP server with tools designed specifically for this application. Prefer Boost tools over manual alternatives like shell commands or file reads.
- Use `database-query` to run read-only queries against the database instead of writing raw SQL in tinker.
- Use `database-schema` to inspect table structure before writing migrations or models.
- Use `get-absolute-url` to resolve the correct scheme, domain, and port for project URLs. Always use this before sharing a URL with the user.
- Use `browser-logs` to read browser logs, errors, and exceptions. Only recent logs are useful, ignore old entries.

## Searching Documentation (IMPORTANT)

- Use `search-docs` before changes that depend on Laravel ecosystem APIs, behavior, configuration, or version-specific syntax. Skip it for copy-only edits and other changes where package documentation is irrelevant. Reuse sufficient results already in context instead of searching again.
- Pass a `packages` array to scope results when you know which packages are relevant.
- Use multiple broad, topic-based queries: `['rate limiting', 'routing rate limiting', 'routing']`. Expect the most relevant results first.
- Do not add package names to queries because package info is already shared. Use `test resource table`, not `filament 4 test resource table`.

### Search Syntax

1. Use words for auto-stemmed AND logic: `rate limit` matches both "rate" AND "limit".
2. Use `"quoted phrases"` for exact position matching: `"infinite scroll"` requires adjacent words in order.
3. Combine words and phrases for mixed queries: `middleware "rate limit"`.
4. Use multiple queries for OR logic: `queries=["authentication", "middleware"]`.

## Project Rules

- This project contains committed, area-grouped rules in `.ai/rules` when that directory exists, including path-scoped framework guidelines under `.ai/rules/boost`. Before you enter plan mode or create/edit any file, you MUST first: open @.ai/rules/index.md (it maps file globs to rule files), read every rule file whose globs cover the path(s) in scope, and run `grep -rin 'keyword' .ai/rules` to catch what a path match alone misses. Do not write code until you have read and are following every matching rule. If `.ai/rules` does not exist, continue without it.

## Artisan

- Run Artisan commands directly via the command line (e.g., `php artisan route:list`). Use `php artisan list` to discover available commands and `php artisan [command] --help` to check parameters.
- Inspect routes with `php artisan route:list`. Filter with: `--method=GET`, `--name=users`, `--path=api`, `--except-vendor`, `--only-vendor`.
- Read configuration values using dot notation: `php artisan config:show app.name`, `php artisan config:show database.default`. Or read config files directly from the `config/` directory.

## Tinker

- Execute PHP in app context for debugging and testing code. Do not create models without user approval, prefer tests with factories instead. Prefer existing Artisan commands over custom tinker code.
- Always use single quotes to prevent shell expansion: `php artisan tinker --execute 'Your::code();'`
  - Double quotes for PHP strings inside: `php artisan tinker --execute 'User::where("active", true)->count();'`

=== php rules ===

# PHP

- Always use curly braces for control structures, even for single-line bodies.
- Use PHP 8 constructor property promotion: `public function __construct(public GitHub $github) { }`. Do not leave empty zero-parameter `__construct()` methods unless the constructor is private.
- Use explicit return type declarations and type hints for all method parameters: `function isAccessible(User $user, ?string $path = null): bool`
- Follow existing application Enum naming conventions.
- Prefer PHPDoc blocks over inline comments. Only add inline comments for exceptionally complex logic.
- Use array shape type definitions in PHPDoc blocks.

=== deployments rules ===

# Deployment

- Laravel can be deployed using [Laravel Cloud](https://cloud.laravel.com/), which is the fastest way to deploy and scale production Laravel applications.

=== tests rules ===

# Test Enforcement

- Add or update tests for behavior and logic changes when a test provides meaningful regression coverage.
- Pure copy, styling, and layout-only changes do not require new or updated tests.
- When test coverage applies, run the affected tests and ensure they pass.
- Test the changed behavior and its important failure modes, but do not add tests beyond them.
- Read the `testing-best-practices` skill before writing tests.

=== laravel/core rules ===

# Do Things the Laravel Way

- Use `php artisan make:` commands to create new files (i.e. migrations, controllers, models, etc.). You can list available Artisan commands using `php artisan list` and check their parameters with `php artisan [command] --help`.
- If you're creating a generic PHP class, use `php artisan make:class`.
- Pass `--no-interaction` to all Artisan commands to ensure they work without user input. You should also pass the correct `--options` to ensure correct behavior.

### Model Creation

- When creating new models, create useful factories and seeders for them too. Ask the user if they need any other things, using `php artisan make:model --help` to check the available options.

## APIs & Eloquent Resources

- For APIs, default to using Eloquent API Resources and API versioning unless existing API routes do not, then you should follow existing application convention.

## URL Generation

- When generating links to other pages, prefer named routes and the `route()` function.

## Testing

- When creating models for tests, use the factories for the models. Check if the factory has custom states that can be used before manually setting up the model.
- Faker: Use methods such as `$this->faker->word()` or `fake()->randomDigit()`. Follow existing conventions whether to use `$this->faker` or `fake()`.
- When creating tests, make use of `php artisan make:test [options] {name}` to create a feature test, and pass `--unit` to create a unit test. Most tests should be feature tests.

=== laravel/v12 rules ===

# Laravel 12

- CRITICAL: ALWAYS use `search-docs` tool for version-specific Laravel documentation and updated code examples.
- This project upgraded from Laravel 10 without migrating to the new streamlined Laravel file structure.
- This is perfectly fine and recommended by Laravel. Follow the existing structure from Laravel 10. We do not need to migrate to the new Laravel structure unless the user explicitly requests it.

## Laravel 10 Structure

- Middleware typically lives in `app/Http/Middleware/` and service providers in `app/Providers/`.
- There is no `bootstrap/app.php` application configuration in a Laravel 10 structure:
    - Middleware registration happens in `app/Http/Kernel.php`
    - Exception handling is in `app/Exceptions/Handler.php`
    - Console commands and schedule register in `app/Console/Kernel.php`
    - Rate limits likely exist in `RouteServiceProvider` or `app/Http/Kernel.php`

## Database

- When modifying a column, the migration must include all of the attributes that were previously defined on the column. Otherwise, they will be dropped and lost.

- Laravel 12 allows limiting eagerly loaded records natively, without external packages: `$query->latest()->limit(10);`.

### Models

- Casts can and likely should be set in a `casts()` method on a model rather than the `$casts` property. Follow existing conventions from other models.

=== livewire/core rules ===

# Livewire

- Livewire allows you to build dynamic, reactive interfaces in PHP without writing JavaScript.
- You can use Alpine.js for client-side interactions instead of JavaScript frameworks.
- Keep state server-side so the UI reflects it. Validate and authorize in actions as you would in HTTP requests.

=== pint/core rules ===

# Laravel Pint Code Formatter

- If you have modified any PHP files, you must run `vendor/bin/pint --dirty --format agent` before finalizing changes to ensure your code matches the project's expected style.
- Do not run `vendor/bin/pint --test --format agent`, simply run `vendor/bin/pint --format agent` to fix any formatting issues.

=== pest/core rules ===

# Pest

- This project uses Pest. Create tests with `php artisan make:test --pest {name}`.
- Do not include the test suite directory in `{name}`. Use `SomeFeatureTest`, not `Feature/SomeFeatureTest`.
- Read the `testing-best-practices` skill for guidance on coverage, naming, structure, dependency isolation, and review.
- Do not delete tests or test files without approval. They are part of the application.

## Running Tests

- Run the narrowest set of tests that covers the change. Pass a file path or `--filter=testName` to `php artisan test --compact`.
- Rerun a test after each change to it.
- Run `vendor/bin/pest` to call the test runner directly. It accepts the same file path and `--filter=testName` arguments.

</laravel-boost-guidelines>
