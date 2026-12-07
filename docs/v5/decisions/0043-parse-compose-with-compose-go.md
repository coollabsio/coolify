# Decision 0043: Parse Compose files with compose-go

**Status: Proposed, test first**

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
