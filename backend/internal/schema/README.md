# Database migrations in Go

`coolify migrate` replaces `php artisan migrate`. It creates the schema on an empty PostgreSQL 15 database, and upgrades the database of any Coolify v4 release. It uses the same names, rows and batches in the table `migrations` as Laravel, so PHP and Go can take over from each other.

Each file in `database/migrations` has a file with the same name in `migrations/`. `file.go` describes the comments that steer a file. The migrations that need more than SQL have a function in `functions.go`.

## Add a migration

1. Write the PHP migration, and run `scripts/convert-laravel-go-migrations`. It writes the SQL that Laravel sends to an empty database.
2. If the new file starts with `-- CHECK:`, the migration reads or changes rows, or has a condition. Finish the file by hand, and remove the line.
3. Run `scripts/test-laravel-go-schema`. It migrates filled databases of older releases with PHP and with Go, and compares the schema and all rows. If the migration looks for special values, add them to `scripts/laravel-go-schema-support/fill.php` first.

A released migration does not change, in PHP or in Go.

## Differences from PHP

- A second container waits until the first one has finished. `migrate --isolated` of PHP ends at once and reports success.
- A migration and its row in the table `migrations` commit together. An error stops the upgrade, and the next start continues with the same migration. Some PHP files catch the error, and count as done with their work undone. Go does this only for the files with `-- a failure undoes this file, as in PHP`.
- Go imports the service domains of `2026_11_26_160000` in every upgrade. The PHP file saves a column that a later migration adds, so an upgrade that runs both leaves the domains behind.
- Go skips this import for a service with an environment variable that the `APP_KEY` cannot read.
- PHP of today cannot upgrade a database with servers from before `v4.0.0-beta.361`. Go can.
