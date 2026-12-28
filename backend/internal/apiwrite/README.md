# Add a write area

`COOLIFY_API_WRITES=true` turns on every write area. It needs `COOLIFY_API_EFFECTS`, `COOLIFY_EXTENDED_API` and `COOLIFY_QUEUE_URL`. Copy the tag area. It uses a [typed model](../../models/README.md), which this package writes. Code for several kinds of resources uses the records of this package, as in the example below:

| File | Content |
| --- | --- |
| `backend/handlers/api/tags/tags.go` | The handlers |
| `backend/routes/api.go` | `r.Write("POST /tags", tags.Create)` for each route, in the function of the resource |
| `tests/Support/LaravelGoWrites/tags.php` | The requests that PHP and Go must answer in the same way |

Register a route only when its case passes. `TestRouteInventory` then counts it.

## Write a handler

```go
func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()                          // validateIncomingRequest() and $request->all()
	if err != nil {
		return nil, err
	}
	app, err := c.Find("application", c.Param("uuid"))  // 404 for another team or outside the grants
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", app); err != nil {  // 403 with the message and audit event of the policy
		return nil, err
	}
	errs := in.Validate(apiwrite.MessagesOf("combinedMessages()"),
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false)")...),
		apiwrite.F("ports", "nullable|string"),
	).Extra(in, "name", "ports")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if err := app.Fill(in.Only("name").Map); err != nil {
		return nil, err
	}
	if err := c.Save(app.Record); err != nil {   // Dirty check, casts, model audit event, search cache
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("uuid", app.UUID()))
}
```

Keep the order of the checks in the PHP controller.

- **Transaction.** A returned error rolls back, and a returned response commits. `Fail`, `FailMessage`, `NotFound`, `Invalid` and `Denied` are errors that carry a response. PHP has no transaction in most controllers: where it keeps rows although a later step fails, call `c.Commit()` before that step.
- **After the commit.** `c.Dispatch(handoff.Job{...})` starts a PHP job or broadcast event. `c.AfterCommit`, `c.ForgetCache` and `c.ClearSearchCache` also wait. A failed commit or a failed side effect gives a 503 "outcome unknown".
- **Outside calls.** `c.Remote` runs SSH commands and `c.HTTP` sends requests. Call `c.Commit()` first, so no row stays locked.
- **Audit.** `c.Create`, `c.Save` and `c.Delete` write the model event of `Auditable`. Add `c.Audit("api.tag.created", ...)` for each `auditLog()` call.
- **Time.** Use `c.Now()`. `time.Now()` and SQL `now()` fail the comparison.
- **Values.** JSON integers are `int64`, other numbers `float64`, objects `*Map`, lists `[]any`. `Get` gives the cast value of a column, and `Raw` the stored one.
- **Team-owned records** such as keys: `c.Load("private_key", "team_id=$1 AND uuid=$2", c.P.TeamID, uuid)`, then `c.AuthorizeTeam` or `c.AuthorizeAdmin`. Always put the team in the query.

## Port model and rule code

`models.json` and `patterns.json` come from PHP. Write them again with `scripts/test-laravel-go-writes --update-metadata`.

- An error `... is not ported` names a mutator, accessor or model event. Port it in `hooks_<model>.go` with `RegisterMutator`, `RegisterAccessor` or `RegisterHook`. Never leave it out, because PHP writes other rows there.
- A class in `app/Rules` becomes a `RuleFunc` in `rule_<name>.go`. The URL rules are in `internal/outbound`.
- Add another `ValidationPatterns` call to `tests/Support/LaravelGoWrites/Support/Patterns.php`. A closure in it needs an entry in `closureRules`; `applicationDomainRules` has none yet.
- `date`, `after`, `before`, `exists`, `unique` and file rules are not ported. An unknown rule panics.

These files are shared. Pull the current content before you edit one, and add your own file where you can.

## Compare with PHP

```bash
scripts/test-laravel-go-writes tags          # one area
scripts/test-laravel-go-writes --show tags   # with the values that differ
scripts/test-laravel-go-writes --validator   # the validator and string functions
```

A case file returns `run`, and `fixtures` for more rows. `run` executes once in PHP and once in Go, each in its own copy of the database, so its PHP code can also change rows between calls. For an intended difference, call `$call->differs('rows.audit_events')` with the parts that differ before the call, and check the result of Go in `go_rules.php`. For routes that only Go has, add `'runtimes' => ['go']`: then each call only checks its status, and `run` must check the rest.

```php
return [
    'fixtures' => fn (object $f) => $f->redis = Fixtures::database($f, 'redis'),
    'run' => function (object $f, Calls $call): void {
        $call('PATCH', "/api/v1/databases/{$f->redis->uuid}", ['name' => 'x'], 422);
        $uuid = $call('POST', '/api/v1/tags', ['name' => 'blue'], 201, role: 'write')['uuid'];
    },
];
```

- After each call the harness compares the status, headers, body, all changed rows, audit events, queued jobs, cleared caches, SSH commands and HTTP requests.
- `$f` has the team `store` with one resource of each kind, and `$f->other` with the same for another team. See `Fixtures.php` for the roles.
- The default role is `root`, a token with the root ability of a team admin. Cover `anonymous`, `read`, `deploy`, `write`, `member`, `granted`, `foreign`, `scoped` and `scopedElsewhere`.
- `$call->outside(ssh: [...], http: [...])` sets the replies of servers and providers. PHP must use each reply when a call succeeds; add `'optional' => true` to a reply that it does not always need. `$call->random(['postgres_password'])` names generated values. `$call->watchCache('key')` checks another cache key.
- Break each group of routes once in Go, and see the case fail.
