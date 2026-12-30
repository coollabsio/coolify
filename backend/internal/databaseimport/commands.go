// Package databaseimport restores a backup into a running database. It ports
// App\Actions\Database\StartDatabaseImport for standalone databases and for the
// databases of a service, with the restore scripts that run in their containers.
package databaseimport

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"

	"app/internal/remote"
)

// The scripts are the output of DatabaseImportCommandBuilder, which documents
// their rules. "{{name.awk}}" stands for the quoted text of that file.
//
//go:embed scripts
var scripts embed.FS

func script(name string, values ...string) string {
	text := read(name)
	for _, filter := range []string{"mysql_databases.awk", "mysql_statements.awk", "postgresql_data.awk", "cassandra_keyspaces.awk"} {
		if strings.Contains(text, "{{"+filter+"}}") {
			text = strings.ReplaceAll(text, "{{"+filter+"}}", remote.Quote(read(filter)))
		}
	}
	pairs := make([]string, len(values))
	for i := range values {
		if pairs[i] = values[i]; i%2 == 0 {
			pairs[i] = "{{" + values[i] + "}}"
		}
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

func read(name string) string {
	text, err := scripts.ReadFile("scripts/" + name)
	if err != nil {
		panic(err) // The names are constants of this package.
	}
	return string(text)
}

// kinds are the supported databases, by a part of the name of their type. "mariadb" comes before "mysql" in PHP.
var kinds = [][2]string{{"postgres", "postgresql"}, {"mariadb", "mariadb"}, {"mysql", "mysql"}, {"mongo", "mongodb"}, {"sqlite", "sqlite"}, {"influxdb", "influxdb"}, {"cassandra", "cassandra"}}

func kindOf(databaseType string) string {
	i := slices.IndexFunc(kinds, func(kind [2]string) bool { return strings.Contains(strings.ToLower(databaseType), kind[0]) })
	if i < 0 {
		return ""
	}
	return kinds[i][1]
}

var supabaseImage = regexp.MustCompile(`(^|/)supabase/postgres(:|@|$)`)

// restoreScript is buildRestoreCommand(). path is the backup in the container.
func (t Target) restoreScript(kind, path, sqliteFile string, s source) string {
	return "backup=" + remote.Quote(path) + "\n" + read("prelude.sh") + t.restore(kind, sqliteFile, s)
}

func (t Target) restore(kind, sqliteFile string, s source) string {
	when := func(condition bool, text string) string {
		if condition {
			return text
		}
		return ""
	}
	switch kind {
	case "postgresql":
		// Supabase images accept other users only over TCP.
		checks := when(supabaseImage.MatchString(t.Image), "export PGHOST='127.0.0.1'\n") + read("postgresql_checks.sh")
		if s.dumpAll {
			return checks + read("postgresql_all.sh")
		}
		target := `db=${POSTGRES_DB:-$pg_user}
check_target() { check_connection; }`
		if s.postgresDatabase != "" {
			missing := `fail "The database \"$db\" does not exist. Create it first, or select the option to create it. Nothing was changed."`
			if s.createDatabase {
				missing = `createdb -U "$pg_user" "$db" || fail "The database \"$db\" could not be created. Nothing was changed."`
			}
			target = script("postgresql_target.sh", "database", remote.Quote(s.postgresDatabase), "missing", missing)
		}
		var suffix [16]byte
		rand.Read(suffix[:])
		return checks + script("postgresql"+when(s.replaceExisting, "_replace")+".sh",
			"target", target, "owners", when(!s.keepOwners, " --no-owner --no-acl"), "suffix", hex.EncodeToString(suffix[:]))
	case "mysql", "mariadb":
		prefix, variables := strings.ToUpper(kind), ""
		if kind == "mariadb" {
			// MariaDB images also read the MYSQL_ variables, and some set only those.
			for _, name := range []string{"USER", "PASSWORD", "DATABASE", "ROOT_PASSWORD"} {
				variables += `: "${MARIADB_` + name + `:=${MYSQL_` + name + `:-}}"` + "\n"
			}
		}
		return variables + script("mysql"+when(s.dumpAll, "_all")+when(s.dumpAll && s.restoreMySQLUsers, "_users")+".sh", "binary", kind, "prefix", prefix)
	case "mongodb":
		return script("mongodb.sh", "drop", when(s.replaceExisting, " --drop"))
	case "sqlite":
		return script("sqlite.sh", "file", remote.Quote("/var/lib/sqlite/"+sqliteFile))
	case "influxdb":
		return read("influxdb.sh")
	}
	return script("cassandra.sh")
}

// scanCommand is buildPostgresSafetyCommand().
func scanCommand(container, path string) string {
	return "docker exec " + container + " sh -c " + remote.Quote(script("postgresql_scan.sh", "path", remote.Quote(path)))
}

// streamFromHelper decompresses /tmp/restore in a helper container, streams the result into the database container
// and removes the helper.
func streamFromHelper(helper, container, path string) []string {
	target := remote.Quote(path)
	writer := "cat > " + target + " && [ -s " + target + " ] || { echo 'The backup is empty or could not be read.' >&2; exit 1; }"
	return []string{
		"docker exec " + remote.Quote(helper) + " sh -c " + remote.Quote(read("normalize.sh")),
		"docker exec " + remote.Quote(helper) + " cat /tmp/restore.prepared | docker exec -i " + remote.Quote(container) + " sh -c " + remote.Quote(writer),
		removeHelper(helper),
	}
}

func removeHelper(helper string) string {
	return "docker rm -f " + remote.Quote(helper) + " 2>/dev/null || true"
}
