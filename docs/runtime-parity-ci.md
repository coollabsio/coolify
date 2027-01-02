# PHP and Go regression checks in CI

**Proposal only.** Keep current workflows, required checks and release settings unchanged.
PHP remains the production reference. Use changed files to select tests. Use observed
behavior to decide whether a change introduces a regression. Do not block a merge solely because
only one runtime changed.

## What this branch checks today

| Check | Coverage and limits |
| --- | --- |
| [PHP on SQLite](../.github/workflows/test-suite.yaml) and [PostgreSQL 15](../.github/workflows/tests-pgsql.yaml) | Pull requests and pushes to `main` and `next` each use three shards per database. [The ratchet](../scripts/test-ratchet) checks combined JUnit results against separate known failure lists. Some comparison tests [skip without a Go binary](../tests/Feature/LaravelGoExtendedApiTest.php). A green PHP run cannot prove parity. |
| [Migration workflow](../.github/workflows/laravel-go.yaml) on pull requests | Selected Go, image and script paths trigger build, image and vulnerability checks plus [Go race tests and focused PHP comparisons](../scripts/test-laravel-go) for API, projects, MCP, token abilities and queues. Frontend paths select Svelte and JavaScript checks. Both the trigger and the `changes` job filter paths. PHP routes, migrations, comparison fixtures and most comparison scripts alone miss these comparisons. |
| [API](../backend/bootstrap/inventory_test.go), [web](../backend/bootstrap/web/inventory_test.go) and [job](../backend/cmd/coolify/jobs_test.go) inventories | Go tests check registration against [the API inventory](laravel-go-api.csv), web exceptions and job coverage. A stale inventory or an unchanged count can hide a behavior change. |
| Migration workflow outside pull requests | Configured for 01:30 UTC daily on `next` and manual runs on the selected ref. The comparison matrix covers reads, four write shards, three job shards, queues and nodes, access and remote operations, transfer, schema, commands, Compose, web core and six web shards. It reports failed commands. It has no baseline for individual differences. |
| [End-to-end tests](../.github/workflows/e2e.yaml) | Advisory tests of one image. Automatic runs exclude forks and Dependabot. They do not compare two images. |

**First verify that comparisons can run.** [Open finding M2](laravel-go-open-findings.md)
records a deployment gap. At review time the local refs for the default branch
(`origin/main`) and `origin/next` lacked both the workflow and `scripts/test-laravel-go`.
These refs cannot establish live run history. Before relying on the schedule, verify
workflow availability on the default branch, compatible scripts on the target ref,
and a complete run with the actual checkout SHA of every shard. Pin one target SHA
for the whole run so that changes to `next` cannot mix revisions.

## Proposed rollout

### 1. Start with review

Use the [required parity report](../AGENTS.md#required-parity-report) and the [implementation map](runtime-parity.md#implementation-map). Record the affected behavior, evidence for each runtime
and any intentional difference. Consult the [migration roadmap](laravel-go-roadmap.md)
for scope. Keep Classic Livewire, Go-only worker endpoints and scheduler replacements
explicit. Test each against its own requirements. Keep the existing approval rule
for local compatibility checks.

### 2. Warn on changes to one backend

Add a separate advisory check on every pull request. Compare the merge base with
the head. Include deletions and both names of a rename. Count production PHP
(`app/`, `routes/`, `bootstrap/`, `config/`) and Go (`backend/`) separately.
Exclude tests and documentation from these counts. Classify shared inputs separately.
A Go test alone must not suppress a PHP implementation warning.

Show the affected areas and suggested checks in the job summary. For example,
a PHP tags controller fix should suggest checking Go tag writes and allow the
reviewer to record that Go already handles the case. Suppress the warning for
clearly isolated Classic UI or runtime tooling. Keep shared dependencies in scope.
No label, second file edit or privileged pull request comment is necessary.

### 3. Compare selected behavior without blocking

Start with one small read case and one write case. Reuse the existing scripts and
[disposable PostgreSQL and Redis setup](../scripts/laravel-go-containers.sh).
Measure duration, skipped cases and inconsistent results before expanding.
Use the union of affected areas from both runtimes.

| Change | Suggested selection |
| --- | --- |
| API routes, handlers, validation or models | Core comparisons plus matching [read cases](../tests/Support/LaravelGoExtended) and [write cases](../tests/Support/LaravelGoWrites). Pilot examples are `scripts/test-laravel-go-extended base` and `scripts/test-laravel-go-writes tags`. Compare status, headers, body and saved state. |
| Policies, middleware, team scope or token abilities | Exercise the [actor matrix](../tests/Fixtures/authz/matrix.yaml) through PHP and [Go](../scripts/test-laravel-go-access). Include denied reads, unchanged state after denied writes and cross-team cases. |
| Migrations or Go schema | Use [schema comparisons](../scripts/test-laravel-go-schema) with release tags and full history. Check fresh installs, upgraded rows and migration records. |
| Jobs, queue formats, deployment or server operations | Select [live job cases](../scripts/test-laravel-go-live-jobs), handoff and import as applicable. Include remote, command or [Compose](../scripts/compare-laravel-go-compose) checks for affected outputs. |
| Svelte pages, web handlers or sessions | Select [web core and affected page cases](../scripts/test-laravel-go-web). Check redirects, access, shared session data and page props. |

Map paths to fixed case names. Never execute commands supplied by a pull request
description or file name. Changes to fixtures, inventories, scripts or normalization
rules must select the checks they affect. For shared dependencies, unknown backend
paths or an incomplete diff, expand to the full affected suite. Keep full scheduled
comparisons to detect missed mappings. A nightly failure needs investigation on the
recorded revision before anyone attributes it to a pull request.

Use isolated temporary runners, synthetic data, read-only repository access and
no deployment secrets. Apply the same rules to forks. Never run contributor code
in a privileged base-branch job. Report only case IDs, safe field paths, result
categories and revision IDs. Exclude raw payloads, headers, credentials and database dumps.

### 4. Block only proven regressions

Promote one suite at a time. First show repeatable results on an unchanged revision,
a detected intentional mismatch, a passing fix and detection of a missing shard.
Confirm that an unaffected one-runtime change passes. Keep unstable suites advisory.

Use the PHP ratchet principle with a separate comparison record. The current PHP
ratchet expects PHP suite coverage. A [single Pest test](../tests/Feature/LaravelGoExtendedApiTest.php)
can also contain many requests. Add per-case reporting before enforcing these results.

1. Produce an expected case list before execution. Identify each case by suite,
   scenario, operation, actor and database or runtime mode. Keep shard numbers out
   of identities. Record each differing assertion, field and safe expected/actual
   category. Fix clocks and generated IDs where possible. Review any exclusions.
2. Establish the initial list of existing differences from a complete, reviewed
   target-branch run. Record an owner, reason and removal condition for each entry.
   Use the trusted base revision for comparison. Never accept new exceptions from
   the pull request under test. Keep intentional scope exclusions separate.
3. Compare the proposed merge result with the base for the same selected cases
   and environment. Reuse verified results only for an exact revision, case set
   and comparison version. If evidence is stale, rerun the base. For a new case,
   use an independent contract assertion and review any difference on the base.
4. Collect every selected shard. Reject missing, duplicate, skipped or unexpected
   results as incomplete. Check for removed cases against the base inventory.
   Require review of intentional removals and changes to the comparison rules.
   Never treat an absent result as a fix.

| Evidence | Decision for an enforced suite |
| --- | --- |
| All selected cases match the contract and each other | Pass. A documentation-only change with no selected cases gets an explicit out-of-scope result. |
| Same reviewed difference on base and proposed merge | Report it and pass. Ignore baseline entries outside the selection. |
| New difference, changed difference or return of a fixed difference | Fail. A fix in another case cannot offset it. Compare each runtime with its own base to locate the change. |
| Reviewed difference now passes | Remove that entry in the fix. Verify removal against a completed case. Keep unrelated entries unchanged. |
| Both runtimes agree but violate an independent contract | Fail the contract check. Preserve correct behavior when PHP has a known defect. Never copy a defect to make the comparison pass. |
| Crash, timeout, inconsistent rerun, missing evidence or unreviewed pre-existing difference | Mark inconclusive. Retry on the same revision and investigate. Withhold a required pass until resolved. Never add an automatic exception. |

Use one stable aggregate check on every pull request to a protected target.
Make it required only after the advisory trial and explicit maintainer approval.
Keep existing checks independent. If the comparison infrastructure becomes unreliable,
return only the affected suite to advisory status with an owner and a condition for
restoring enforcement.

### 5. Verify readiness separately

Before a production switch, require a complete run on the exact candidate with
no unexplained skips or unresolved differences in shared behavior. Review intentional
runtime exclusions and confirm coverage of all shared operations. Verify the supported
database and upgrade paths, queue continuity, authorization, both images against
the same API and Svelte journeys, and [upgrade and rollback](upgrade-test.md).
Record the evidence and obtain explicit release approval. A passing pull request
never switches the production runtime.
