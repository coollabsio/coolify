# Typed models

One struct for each table. `read.go` reads with SQL conditions, and the engine in `internal/apiwrite` writes. The engine keeps the rules that PHP has: mutators, casts, hooks, audit events, search cache and soft deletes. There is no query builder: all queries are SQL.

```go
server, err := models.Load[models.Server](u.Ctx, "team_id=$1 AND uuid=$2", team, uuid) // Locks the row. nil without a row.
tags, err := models.List[models.Tag](ctx, "name", "team_id=$1", team)
last, err := models.First[models.Tag](ctx, "id DESC", "team_id=$1", team) // The order comes first, "" for a unique row.
taken, err := models.Exists[models.Tag](ctx, "team_id=$1 AND name=$2", team, name) // Also Count.
name, err := models.Value[models.Tag, string](ctx, "name", "id=$1", id) // sql.ErrNoRows without a row.
ids, err := models.Pluck[models.Tag, int64](ctx, "id", "name LIMIT 10", "team_id=$1", team)

tag, err := models.Create[models.Tag](u.Ctx, apiwrite.M("name", name, "team_id", team))
err = models.Update(u.Ctx, tag, apiwrite.M("name", name)) // tag has the stored values afterwards.
err = models.Delete(u.Ctx, tag)                           // A soft delete, when the model has it.
```

- **Records.** A `*apiwrite.Record` is a row without a type. The engine, its hooks, migrations, copies of all columns, and code for several kinds (the ten databases, a "resource") use it. New code with one fixed kind takes and returns the model. A model and a record follow the same rules. `Record(ctx, m)` makes a record of a model, and a save of it changes `m`. `Of[Server](rec)` makes a model of a record. It is a copy: a later change or save of the one does not show in the other. Keep a record for values that are set in steps before one save, and for `SaveWithoutHooks`, `SaveWithoutAudit` and `DeleteWithoutEvents`. A new record has only the attributes that were set, and a model has all columns, so a JSON reply of the two can differ.
- **Context.** `Unit.Ctx` and `Call.Ctx` use the transaction of the unit, together with the SQL on `Unit.Tx`. `api.Context.ModelContext()` and `webauth.Context` read only. A write without a unit fails.
- **Team.** Put the team in each query. For a model with a `TeamCondition` (`owned.go`), use the functions with the suffix `Owned`, for example `LoadOwned` or `ListOwned`: `models.LoadOwned[models.Tag](u.Ctx, team, "uuid=$2", uuid)`. The team is `$1`, so your arguments start at `$2`. The condition `true` gives all rows of the team. `LoadOwnedRecord` and `ListOwnedRecords` give records. A test refuses `team_id=$1` in the condition of such a model. This does not check access grants: use `Call.Find` and `Authorize` for them. `TestReadsByUUIDHaveATeam` in `internal/sqlcheck` fails for a read by UUID in `handlers`, `internal/mcp` or `internal/webaction` that has no team and no parent record.
- **ID.** A key is an `int64`, and a nullable key is `*int64`. 0 is a real ID: the root team, the localhost server and other records of the instance have it. Never read 0 as "no ID" or "not saved". Use `nil` for that.
- **Fields are stored values.** A `Secret` is encrypted (`Open`, `Text`), and a `JSON` is text (`Decode`). A field does not run the accessor of PHP. `models.Get(ctx, &m, "status")` does. For a server it also gives the default of the proxy redirect.
- **Bulk writes.** `DeleteWhere[models.Star](u.Ctx, "user_id=$1", user)` runs no hooks and refuses a model with soft deletes. Write a bulk update as SQL on `Unit.Tx`, and set `updated_at`.
- **Deleted rows** are left out. `models.WithTrashed(ctx)` as the context of one call includes them.
- **Relations.** Do not query in a loop. `models.Related[models.Service](ctx, ids)` gives the models by ID, and `models.RelatedMany[models.Environment](ctx, "name", "project_id", projects)` the models of each parent. Take the IDs from records that the caller may see, because these functions do not check a team.
- **Joins and reports** are SQL. `models.Select[R](ctx, sql, args...)` reads the rows into a struct with `db` tags. Alias two columns with the same name.
- **One parameter, one type.** PostgreSQL gives each `$n` one type. Cast it, or use two parameters.
- `internal/sqlcheck` lets PostgreSQL check the fixed SQL of the module. It skips SQL that is built at run time.

A new column needs a field here. `db` is the column, and a nullable column is a pointer. Use `json:"-"` for a hidden column. PostgreSQL sets the defaults. A new table also needs an entry in `models.json`.
