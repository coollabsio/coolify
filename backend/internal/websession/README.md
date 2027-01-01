# Signed-in web pages in Go

The server of `backend/cmd/coolify` serves Svelte (Inertia) pages with the sessions, cookies and rate limits of the PHP application. It listens on loopback only, behind Nginx. PHP and Go read the same sessions, so users stay signed in when the image changes.

| Package | Contents |
| --- | --- |
| `internal/websession` | Session rows and payloads, cookies, CSRF token, form input |
| `internal/webauth` | Middleware in the order of `app/Http/Kernel.php`, login, 2FA, password confirmation, access, redirects, errors |
| `internal/inertia` | Page object, partial reloads, asset version |
| `internal/webshell` | Shared props (`shell.go`, `nav.go`), HTML document (`document.go`), toasts |
| `routes/web/web.go` | The handler of each route name |
| `handlers/web/<resource>` | The pages and form actions |
| `bootstrap/web/web.go` | Connects the parts and starts the server |

Without `COOLIFY_GO_ONLY=true`, as in the comparisons, Go answers `501` with `X-Coolify-Runtime: unported` and changes nothing when PHP must serve the request: a route without a handler, the classic interface, maintenance mode, a file upload to a route without `HandleUpload`, a user without a team, or a session with a value that Go cannot keep.

## Port a page

1. Add an exported handler to `handlers/web/<resource>`, and `app.Handle("<route name>", <resource>.<Handler>)` to `routes/web/web.go`. Start from `handlers/web/projects`. A form with files needs `app.HandleUpload("<route name>", limit, handler)`. Read them from `c.Files["name"]`.
   A route without a name is registered with its method and path, for example `"GET security"`.
   `TestWebRouteInventory` counts the routes that only PHP serves: lower `missingWebRoutes` when you register one.
   `Handle` panics when the route has middleware that Go does not have. Port the middleware in `webauth/serve.go` first.
2. Load the record. `c.User` and `c.Team` are set. Filter by `c.Team.ID` in the query and return `webauth.Missing("<Model>")` for a record of another team, so that the answer does not tell that it exists.
3. Get the rights from the team of the record: `access, err := c.AccessTo(teamID)`, then `access.Allows("write", project, environment, resource)`. A member can have grants on single projects, so hide records that `OpensProject` or `OpensEnvironment` refuses. Return `webauth.Forbidden` for a denied policy.
4. Return `c.Render("<Component>", inertia.P("title", ..., ...))`. Keep the order and the types of the PHP props: `[]inertia.Props{}` is `[]`, `inertia.P()` is `{}`, and a nil slice is `null`. Use `inertia.Lazy`, `Optional`, `Defer` and `Always` where PHP uses them.
5. Make links with `c.Path(name, params...)` (relative) or `c.RouteURL` (absolute). Both escape the parameters.
6. The pages of one project, server, storage, destination or git source get their breadcrumb switcher from `shellBreadcrumbs`.

## Port a form action

1. Register the route name of the action in `routes/web/web.go`. The CSRF check, the login and the team checks run before the handler.
2. Read values with `c.Input.String("name")`. Never put `c.Input` into a query or a log.
3. Look the record up in the teams of the user, not in the session team, when the PHP action does so: the user can switch teams in another tab.
4. Return `webauth.Fail("field", "message")` for a validation error. It goes back to the form with the errors and the old input, or answers `422` to JSON.
5. Many PHP controllers answer a failed form with the page itself. Call `c.Flash("toast", ...)`, then `c.RenderAs(path)`, then the function of the page. `c.RenderAt(url)` sets the exact address of the page instead.
6. Write with `c.Write(func(u *apiwrite.Unit) error {...})`: one transaction with the model audits, queued jobs and cleared caches of the API routes. Audit events get the actor type `user`. `webauth.Keep(err)` commits and then returns the error. `c.Acting()` is the service for a shared action that opens its own transactions. `c.Form()` is the input for the validator of `apiwrite`, and `webauth.Errors(errs)` its result for the form.
7. Then return `c.Redirect(c.Path(...))` or `c.Back()`. Never redirect to a URL from the input. Outside a transaction, `c.Audit(...)` adds an audit event.
8. After a password change, call `c.SignOutEverywhere(userID)`.
9. Return `webauth.Unported("reason")` only before the first write.

## Prove it

Add `tests/Support/LaravelGoWeb/pages/<area>.php`. `inBothRuntimes()` runs a scenario in PHP and in Go from the same rows. It compares every response, the props, the cookies, the session, the rows of all tables, the audit events, the queued jobs, the SSH commands and the HTTP requests. `$browser->outside(ssh: [...], http: [...])` sets the replies of servers and providers, and `$browser->random(['network'])` names fields with a generated value.

```bash
scripts/test-laravel-go-web --filter='project pages'
LARAVEL_GO_WEB_FILES="backend/routes/web/web.go backend/handlers/web/x" scripts/test-laravel-go-web --filter='x pages'   # HEAD with only these uncommitted paths
UPDATE_LARAVEL_GO_WEB=1 scripts/test-laravel-go-web --filter='generated files'   # after a change of routes/web.php or layouts/base.blade.php
```

`$browser->login('member')` signs in and fails when it did not. `submitLogin()` only sends the login form.

A scenario fails when PHP refuses each of its requests and the scenario does not say so. Call `$browser->onlyRefusals()` when the name of the case says that, or `onlyRefusals(false)` when a request must succeed. The older cases have a line in `tests/Support/LaravelGoWeb/refusals.json` instead, which also lists the replies of `outside()` that PHP did not use. `UPDATE_LARAVEL_GO_WEB=1` writes the lines of the selected cases. Read each changed line before you commit it.

Cover the owner, a member, a member with grants, a guest, and a user of another team. Break the Go code once and see the test fail.
