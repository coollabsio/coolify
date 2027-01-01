# Decision 0043: Parse Compose files with compose-go

**Status: Rejected for the PHP application on 2026-12-14 (see "Test result"). Rejected for the Go application on 2026-12-31 (see "Go application").**

**Date: 2026-12-07**

## Context

Coolify parses Compose files with its own PHP code. Stacks on Nodes reuse
helpers of the v4 service parser in `NodeStackComposeMapper` and resolve the
Compose interpolation (`${VAR:-default}`, `$$`) themselves (decision 0023).
`bootstrap/helpers/parsers.php` has about 4,100 lines and the stack classes
in `app/Services/NodeStack/` about 2,600, with many fixes for parts of the
Compose specification.

[compose-go](https://github.com/compose-spec/compose-go) is the parser that
Docker Compose uses. It loads, interpolates, merges, validates, and normalizes
a Compose file. It is a Go library, so PHP cannot call it directly.

Compose does not place services on more than one host. Coolify must still
turn each service into a cluster workload with placement, replicas (decision
0042), volumes, and network rules. compose-go replaces the parser, not the
stack model.

## Decision

- Parse and validate Compose files of stacks with compose-go, through a small
  Go program in the Coolify container. PHP sends the file and the environment
  on stdin and gets the normalized project as JSON, or the errors.
- Coolify generates the `SERVICE_*` values first, as today, and passes them
  as the environment. compose-go then resolves the interpolation.
  `NodeStackComposeMapper` reads the normalized JSON and keeps the Coolify
  steps: magic variables, domains, availability checks, and the mapping to
  workloads.
- The program has a pinned version, like Flux (decision 0021). It does not
  run on Nodes, so a parse does not need an online Node.
- The v4 parser for legacy servers does not change.

## Test before acceptance

The decision becomes accepted when a test shows all of these:

- Every template of `templates/compose` and every case of the stack tests
  gives the same workloads as `NodeStackComposeMapper` today, or a difference
  that is a correct fix.
- The errors are clear enough to show to the user.
- A parse takes less than 100 ms for the largest template, and the binary adds
  less than 20 MB to the image.

## Consequences

- The stack parser follows the Compose specification without own fixes.
- The Coolify image gets one more Go program to build and pin.

## Not decided here

- The use of compose-go for v4 applications and services.
- Running a stack with the Compose SDK on a Node.

## Test result (2026-12-14)

### Program and place

- `tools/compose-parse/main.go` loads one file with compose-go v2.18.0 (the
  latest release on 2026-12-14). It reads `{"compose": ..., "environment":
  {...}}` on stdin and writes the normalized project as JSON, or the errors.
- `tools/compose-parse/compare.php` sends each file through the PHP path and
  through compose-go. Both paths end in the same
  `NodeStackCompose::unavailableReason()` (all capabilities on) and
  `NodeStackComposeMapper::services()`, and the script compares the services
  field by field. `tools/compose-parse/results.md` lists the result of each
  file.
- The test code is in `tools/` of this repository, with its own `go.mod`:
  the comparison needs the PHP mapper, the program does not ship, and an own
  module does not change the Sentinel module. If a later decision ships the
  program, put it in the Sentinel repository (`cmd/compose-parse`). The
  Coolify image already copies pinned Go programs from the Sentinel release
  images (Flux, decision 0021).
- Not compared: the inline Compose files of `tests/Feature/NodeStackTest.php`.

Run it:

```bash
cd tools/compose-parse && go build -trimpath -ldflags="-s -w" -o /tmp/compose-parse . && cd ../..
php tools/compose-parse/compare.php /tmp/compose-parse /tmp/compose-report.json   # also writes /tmp/compose-report.md
```

### The criteria

| Criterion | Result | Met |
| --- | --- | --- |
| The same workloads for every template, or a correct fix | 327 of 407 templates are equal, and 38 differ only in the order of keys. 8 differ, 29 are refused only by compose-go, and 5 are refused by both with another text. | No |
| Errors that Coolify can show to the user | The texts of compose-go are technical (see "Error texts"). | No |
| Less than 100 ms for the largest template | `supabase.yaml` (149 KiB): 30 ms parse, 37 ms with the process start (median of 20 runs). All 424 files: median 17 ms, maximum 77 ms for each process. The PHP path: median 1.1 ms, `supabase.yaml` 27 ms. | Yes |
| Less than 20 MB in the image | 6.0 MB for linux/amd64 and 5.6 MB for linux/arm64 (stripped). | Yes |

### Differences

| # | Difference | Files | Correct fix |
| --- | --- | --- | --- |
| 1 | The templates do not declare their named volumes in the top-level `volumes`. Compose refuses this ("refers to undefined volume"). | 340 of 407 before step 1 of the adapter | No. The adapter declares them. |
| 2 | `exclude_from_hc`, `content`, `is_directory` (`isDirectory`), and `mode` of a volume are not Compose keys. The schema refuses them, and `MarshalJSON` drops `x-` keys. | All templates with file mounts | No. The adapter renames them to `x-coolify-*` and back, and writes the output with `MarshalYAML`. |
| 3 | compose-go interpolates the `content:` of a file mount, so `$host` of an nginx file becomes empty. The mapper keeps the content. | appflowy, dify, dozzle-with-auth, and others | No. The adapter escapes each `$` of the content. |
| 4 | `${VAR:?value}` without a value is an error in Compose. The templates use `:?` for a required value with a default, and the PHP path uses the value or an empty string. | 29 templates (26 refused, 3 refused with another text), both reference fixtures | No. Coolify must resolve the required values before the parse. |
| 5 | A default of one service is the value in every service (decision 0023, step 3). Without these defaults in the environment, 31 templates differ (for example the `authentik` worker). | 31 | No. PHP must still read the YAML to find the defaults. |
| 6 | The order of the file is lost: compose-go sorts the services and the keys of `depends_on` and `environment`. The order of the routes (from the environment) and of `ulimits` changes, and the first refused service is another one (`airbyte`). A sync places a new service on the server of the first service. | 38, and `airbyte` | No. The mapper must get the order from the YAML. |
| 7 | A port range (`7882-7889:7882-7889/udp`) becomes 8 published ports. The PHP path does not publish a range and adds a note. | `livekit` | Not decided. The mapper cannot see the range any more. |
| 8 | compose-go keeps the last line break of a `\|` block. The PHP path does not. | `buzz`, `elasticsearch-with-kibana`, `lobe-chat` (command), `garage`, `glance`, `zep` (files) | Yes, with no effect. |
| 9 | compose-go sets `COMPOSE_PROJECT_NAME` to the project name, so `${COMPOSE_PROJECT_NAME:-coolify}` is `stack`, not `coolify`. | `superplane` | Not decided. |
| 10 | Template defects that compose-go finds: the health check of `executor` has `${process.env.PORT\|\|4788}`, which the PHP path makes empty, so the check is broken on Nodes today. `gramps-web` and `langfuse` merge a list with `<<:`, which YAML does not allow. | 3 | Yes. Fix the templates. |
| 11 | Invalid files that the PHP path maps: an unknown key (a typo), `ports` that is not a list, `depends_on` of a service that does not exist, a dependency cycle (refused later by `CreateClusterStack`), and an invalid `${`. | Invalid files | Yes. |
| 12 | A bind source with shell characters (`./data;touch ...`) is refused by the PHP short syntax, not by compose-go. The source becomes a slug volume name on a Node, so it does no harm, and the PHP long syntax accepts it today. | `service-unsafe.yaml` | No risk. |
| 13 | An empty `${COOLIFY_VOLUME_APP}` as a source gives "invalid spec: :/data: empty section between colons", not the PHP text "mounts the host path ${COOLIFY_VOLUME_APP}. Nodes cannot resolve a path with ~ or a variable." | `deno-kv` | No. The text is worse. |

### Error texts

| Case | PHP | compose-go |
| --- | --- | --- |
| YAML syntax | The Compose file is not valid YAML: Malformed inline YAML string at line 5. | failed to parse docker-compose.yaml: yaml: line 5: did not find expected ',' or ']' |
| Duplicate key | The Compose file is not valid YAML: Duplicate key "image" detected at line 4 (near "image: redis"). | failed to parse docker-compose.yaml: yaml: construct errors: line 4: mapping key "image" already defined at line 3 |
| Service is not a map | The service web has no image. | services.web must be a mapping |
| No image | The service web has no image. | service "web" has neither an image nor a build context specified: invalid compose project |
| Service name | The service web;rm -rf / has a name that is not a DNS label (letters, digits, and -). | validating docker-compose.yaml: services additional properties 'web;rm -rf /' not allowed |
| Unknown key | (mapped) | validating docker-compose.yaml: services.web.imagee false schema |
| `ports: 80` | (mapped) | validating docker-compose.yaml: services.web.ports must be a array |
| Required variable | (mapped, empty value) | error while interpolating services.web.environment.[]: required variable MISSING is missing a value: MISSING must be set |
| No services | The Compose file has no services. | (no error: an empty project) |

compose-go names the internal file name and uses schema words ("false
schema", "additional properties", "invalid compose project") and paths such as
`environment.[]`. Coolify must rewrite these texts before it shows them. In
`healthchecks`, the message of `${SECRET_KEY:?${SERVICE_PASSWORD_64_HEALTHCHECKS}}`
is interpolated, so the error text shows a generated password.

### Recommendation: reject for the PHP application

- Two of the four criteria are not met: 80 templates do not give the same
  workloads, and the error texts are not clear enough for users.
- The consequence "without own fixes" does not come true. The test needed
  six steps of its own: declare the volumes, rename the Coolify keys, escape
  the file content, pass the defaults of other services, resolve required
  values, and keep the order of the file. The mapper must also stop its own
  interpolation (the test escapes each `$` as `$$` for it).
- PHP still parses the YAML for the defaults, the order, and the
  availability checks. Only `interpolate()` and `expand()` of the mapper
  (about 80 lines) would go.
- The Coolify template syntax (`:?value`, undeclared volumes, `content:`,
  `exclude_from_hc`) is not Compose, so a strict parser refuses templates that
  run today.
- A pinned program to build and a process for each parse give little in
  return. The parse time and the size are not the problem.

Take now, without compose-go: fix the 3 template defects of difference 10,
and add the checks of difference 11 (unknown keys, `depends_on` of a missing
service) to `NodeStackCompose` if users need them.

## Go application

The Go application (decision 0050) already has a Compose reader for v4
services, `backend/internal/compose`, which reads files as the PHP
application does. `backend/internal/nodestack` uses it and has the mapping
rules of `NodeStackComposeMapper`. The result of both was compared for 491
Compose files, for a stack with and without a repository: it is the same,
except clearer error texts and support for an image with a tag and a digest.

An adapter for compose-go would need differences 1 to 7 and 9 as own code, and
one application would have two readers with different results for one file. So
compose-go is not used.
