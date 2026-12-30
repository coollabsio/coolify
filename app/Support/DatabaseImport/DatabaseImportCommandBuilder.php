<?php

namespace App\Support\DatabaseImport;

use App\Models\ServiceDatabase;
use App\Support\PostgresUser;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use InvalidArgumentException;

class DatabaseImportCommandBuilder
{
    /**
     * Shell helpers shared by every restore script. The backup inside the database
     * container is plain or gzip-compressed (bz2, xz and zip are decompressed by
     * {@see self::buildNormalizeScript()} before it arrives). Every script decides the
     * backup format before it changes anything in the database.
     */
    private const PRELUDE = <<<'SH'
fail() { echo "$1" >&2; exit 1; }
is_gzip() { [ "$(head -c 2 "$backup" | od -An -tx1 | tr -d ' \n')" = 1f8b ]; }
stream() { if is_gzip; then gunzip -c "$backup"; else cat "$backup"; fi; }
header() { stream | head -c "$1" | od -An -tx1 | tr -d ' \n'; }
is_tar() { [ "$(stream | head -c 262 | tail -c 5)" = ustar ]; }
is_text() { [ "$(stream | head -c 65536 | tr -d '\000' | wc -c | tr -d ' ')" = "$(stream | head -c 65536 | wc -c | tr -d ' ')" ]; }
extract_tar() { work=$(mktemp -d) && trap 'rm -rf "$work"' EXIT && stream | tar -xf - -C "$work" || fail 'The tar backup cannot be extracted.'; }
use_single_tar_member() { [ "$(find "$work" -type f | wc -l | tr -d ' ')" = 1 ] && backup=$(find "$work" -type f); }
if is_gzip; then
  gunzip -t "$backup" || fail 'The gzip backup is corrupt or incomplete. Nothing was changed.'
fi

SH;

    /**
     * Streams an all-databases MySQL or MariaDB dump without its system databases. The mysql
     * database holds the users and their passwords (user and global_priv), so restoring it
     * would give the target the source passwords after its next restart. Everything from a
     * switch to a system database (`-- Current Database:` or USE) up to the next switch to
     * another database is dropped, as are the CREATE DATABASE statements of system databases.
     */
    private const MYSQL_SYSTEM_DATABASE_FILTER = <<<'AWK'
function database(line) {
  if (index(line, "`") > 0) { sub(/^[^`]*`/, "", line); sub(/`.*$/, "", line); return tolower(line) }
  gsub(/\/\*[^*]*\*\//, " ", line)
  line = tolower(line)
  sub(/^[ \t]*(use|create[ \t]+(database|schema))[ \t]+/, "", line)
  sub(/^if[ \t]+not[ \t]+exists[ \t]+/, "", line)
  sub(/[ \t;].*$/, "", line)
  return line
}
function is_system(name) { return name == "mysql" || name == "sys" || name == "performance_schema" || name == "information_schema" }
/^-- Current Database: `/ { skip = is_system(database($0)) }
tolower($0) ~ /^[ \t]*use[ \t]/ { skip = is_system(database($0)) }
tolower($0) ~ /^[ \t]*create[ \t]+(database|schema)[ \t]/ { if (is_system(database($0))) { next } skip = 0 }
/^\/\*!40103 SET TIME_ZONE=@OLD_TIME_ZONE/ { skip = 0 }
!skip { print }
AWK;

    /**
     * Prints each statement of a MySQL dump on its own line, so the account change check
     * sees statements that span lines and ignores SQL data. It removes the contents of
     * string literals and comments, keeps the contents of executable comments (MySQL runs
     * them), quoted identifiers and double-quoted text (an identifier with ANSI_QUOTES), and
     * ends a statement at ";", at a custom delimiter (DELIMITER or \d) and at a client command.
     * The quotes of a line are split once, so long extended INSERT lines take linear time.
     */
    private const MYSQL_STATEMENT_FILTER = <<<'AWK'
function emit(t,   r, k) {
  if (dl != ";") { r = ""; while ((k = index(t, dl)) > 0) { r = r substr(t, 1, k - 1) ";"; t = substr(t, k + length(dl)) } t = r t }
  gsub(/;/, "\n", t)
  printf "%s", t
}
function lex(t,   c) {
  while (t != "") {
    if (st == "l") { return }
    if (st == "c") { if (!match(t, /\*\//)) { return } t = substr(t, RSTART + 2); st = ""; emit(" "); continue }
    if (st == "b") { if (!match(t, /`/)) { emit(t); return } emit(substr(t, 1, RSTART)); t = substr(t, RSTART + 1); st = ""; continue }
    if (st == "d") {
      if (!match(t, /["\\]/)) { emit(t); return }
      if (substr(t, RSTART, 1) == "\\") { emit(substr(t, 1, RSTART + 1)); t = substr(t, RSTART + 2); continue }
      emit(substr(t, 1, RSTART)); t = substr(t, RSTART + 1); st = ""; continue
    }
    if (!match(t, /["`#\\]|--|\/\*|\*\//)) { emit(t); return }
    emit(substr(t, 1, RSTART - 1)); c = substr(t, RSTART, RLENGTH); t = substr(t, RSTART + RLENGTH)
    if (c == "\"") { st = "d"; emit(c) }
    else if (c == "`") { st = "b"; emit(c) }
    else if (c == "#") { st = "l" }
    else if (c == "--") { if ((t == "" && eol) || t ~ /^[ \t\r\f\v]/) { st = "l" } else { emit(c) } }
    else if (c == "/*") { if (t ~ /^M?!/) { sub(/^M?![0-9]*/, "", t) } else { st = "c" } emit(" ") }
    else if (c == "*/") { emit(" ") }
    else {
      if (substr(t, 1, 1) == "d") { sub(/^d[ \t]*/, "", t); dl = t; sub(/[ \t].*$/, "", dl); t = substr(t, length(dl) + 1); if (dl == "") { dl = ";" } }
      else { t = substr(t, 2) }
      emit(";")
    }
  }
}
BEGIN { dl = ";" }
{
  if (st == "l") { st = "" }
  if (st == "" && tolower($0) ~ /^[ \t]*delimiter[ \t]/) {
    dl = $0; sub(/^[ \t]*[^ \t]+[ \t]+/, "", dl); sub(/[ \t].*$/, "", dl); if (dl == "") { dl = ";" }
    printf "\n"; next
  }
  n = split($0, p, "'")
  for (i = 1; i <= n; i++) {
    eol = i == n
    if (i > 1) {
      if (st == "s") { if (!esc) { st = ""; emit("''") } }
      else if (st == "") { st = "s" }
      else { p[i] = "'" p[i] }
    }
    if (st == "s") { esc = match(p[i], /\\+$/) && RLENGTH % 2 } else { lex(p[i]) }
  }
  esc = 0
  printf " "
}
END { printf "\n" }
AWK;

    /**
     * mysql and mariadb client commands that run a shell command, write or read a file:
     * system, tee, pager, edit and source, as a long command at the start of a line or as
     * a short command (\!, \T, \P, \e, \.) anywhere. An odd backslash run starts a short
     * command; mysqldump writes a backslash in data as "\\" and escapes only 0, n, r, Z and
     * quotes, so its rows do not match.
     */
    private const MYSQL_CLIENT_COMMAND_PATTERN = '(^|[^\\\\])(\\\\\\\\)*\\\\[!TPe.]';

    private const MYSQL_NAMED_CLIENT_COMMAND_PATTERN = '^[[:space:]]*(system|tee|pager|edit|source)([[:space:]]|;|$)';

    /**
     * Prints a PostgreSQL SQL dump without the table data of its COPY ... FROM stdin blocks. Same
     * rules as DatabaseBackupFileValidator::withoutCopyData(), which documents them: a block starts
     * at a "COPY ... FROM stdin;" line at the top level of the psql lexer and ends at "\." or "\.\r".
     * After a line that psql can read in another way (unsure), every later line is printed.
     */
    private const POSTGRES_COPY_DATA_FILTER = <<<'AWK'
data { if ($0 == "\\." || $0 == "\\.\r") data = 0; next }
{ print }
unsure { next }
/[\200-\377][\\'"$*\/:-]/ { unsure = 1; next }
{
  top = state == ""; copies = 0; commented = 0
  lex($0)
  if (copies && !unsure) {
    if (top && copies == 1 && !commented && state == "" && $0 ~ /^COPY .* FROM stdin;$/) data = 1
    else unsure = 1
  }
}
function lex(line,   i, tok) {
  while (line != "") {
    if (state == "c") {
      if (!match(line, /\/\*|\*\//)) return
      if (substr(line, RSTART, 1) == "/") depth++
      else if (--depth == 0) state = ""
      line = substr(line, RSTART + 2)
    } else if (state == "q") {
      if (!match(line, /\\*'/)) return
      if (RLENGTH % 2 == 0) { unsure = 1; return }
      state = ""; line = substr(line, RSTART + RLENGTH)
    } else if (state == "d" || state == "$") {
      tok = state == "d" ? "\"" : tag
      if (!(i = index(line, tok))) return
      state = ""; line = substr(line, i + length(tok))
    } else {
      if (!match(line, /--|\/\*|['"$:\\]|[A-Za-z_\200-\377][A-Za-z0-9_$\200-\377]*/)) return
      tok = substr(line, RSTART, RLENGTH); line = substr(line, RSTART + RLENGTH)
      if (tok == "--") { commented = 1; return }
      if (tok == "/*") { commented = 1; state = "c"; depth = 1 }
      else if (tok == "'") state = "q"
      else if (tok == "\"") state = "d"
      else if (tok == "$") {
        if (match(line, /^([A-Za-z_\200-\377][A-Za-z0-9_\200-\377]*)?\$/)) { state = "$"; tag = "$" substr(line, 1, RLENGTH); line = substr(line, RLENGTH + 1) }
      } else if (tok == ":") {
        if (substr(line, 1, 1) == ":") line = substr(line, 2)
        else if (line ~ /^[A-Za-z0-9_\200-\377'"]/) { unsure = 1; return }
      } else if (tok == "\\") {
        if (line ~ /^[;:]/) line = substr(line, 2)
        else { if (!(line ~ /^(connect|c|restrict|unrestrict)([ \t]|$)/ && !index(line, "\\"))) unsure = 1; return }
      } else if (tolower(tok) == "copy") copies++
    }
  }
}
AWK;

    /**
     * Checks every statement of a CQL file (DESC SCHEMA output) and prints the keyspaces that it
     * creates, one per line. A statement may only create a keyspace, or a table, type, index,
     * materialized view, function or aggregate in a keyspace that the file created before. Any
     * other statement (DROP, ALTER, INSERT, USE, roles, or a cqlsh command such as SOURCE) prints
     * its first line and exits 2. The head of a statement, up to its keyspace, must be on one line.
     * A statement starts only at the top level: text in a string literal ('...' with '' escapes,
     * $$...$$), a quoted identifier, or a comment (--, //, or a block comment, also over many lines)
     * is skipped. An unquoted name is lowercased, as Cassandra does. A quoted name that is not a
     * plain word prints as is and then fails the name check. Exits 1 at an unterminated string,
     * identifier, or comment.
     */
    private const CASSANDRA_KEYSPACE_FILTER = <<<'AWK'
BEGIN {
  start = 1; ws = "[ \t\r]+"; id = "(\"[A-Za-z0-9_]+\"|[A-Za-z0-9_]+)"; nx = "(IF" ws "NOT" ws "EXISTS" ws ")?"
  in_keyspace = "^CREATE" ws "((CUSTOM" ws ")?INDEX" ws nx "(" id ws ")?ON" ws "|(OR" ws "REPLACE" ws ")?(TABLE|TYPE|MATERIALIZED" ws "VIEW|FUNCTION|AGGREGATE)" ws nx ")"
}
{ lex($0) }
END {
  if (rejected) exit 2
  if (state != "") exit 1
  for (i = 1; i <= count; i++) print keyspaces[i]
}
function keyspace(t,   name) {
  name = t; sub(/^[ \t]*[A-Za-z]+[ \t]+[A-Za-z]+[ \t]+/, "", name)
  if (toupper(name) ~ /^IF[ \t]+NOT[ \t]+EXISTS[ \t]/) sub(/^[A-Za-z]+[ \t]+[A-Za-z]+[ \t]+[A-Za-z]+[ \t]+/, "", name)
  if (substr(name, 1, 1) == "\"") {
    if (match(name, /^"[A-Za-z0-9_]+"/) && substr(name, RLENGTH + 1, 1) != "\"") return substr(name, 2, RLENGTH - 2)
    return name
  }
  sub(/[ \t;(].*$/, "", name)
  return tolower(name)
}
function statement(t,   head, name) {
  sub(/^[ \t\r]+/, "", t); head = toupper(t)
  if (head ~ /^CREATE[ \t]+KEYSPACE[ \t]/) {
    name = keyspace(t)
    if (!(name in created)) { created[name] = 1; keyspaces[++count] = name }
    return
  }
  if (match(head, in_keyspace)) {
    name = substr(t, RLENGTH + 1)
    if (match(name, "^" id "\\.")) {
      name = substr(name, 1, RLENGTH - 1)
      if ((name ~ /^"/ ? substr(name, 2, length(name) - 2) : tolower(name)) in created) return
    }
  }
  print substr(t, 1, 80); rejected = 1; exit 2
}
function lex(t,   c, k, q) {
  while (t != "") {
    if (state == "c") { if (!match(t, /\*\//)) return; t = substr(t, RSTART + 2); state = ""; continue }
    if (state == "s" || state == "d") {
      q = state == "s" ? "'" : "\""
      if (!(k = index(t, q))) return
      t = substr(t, k + 1)
      if (substr(t, 1, 1) == q) t = substr(t, 2)
      else state = ""
      continue
    }
    if (state == "$") { if (!(k = index(t, "$$"))) return; t = substr(t, k + 2); state = ""; continue }
    if (start && t ~ /[^ \t\r]/ && t !~ /^[ \t\r]*(--|\/\/|\/\*)/) statement(t)
    if (!match(t, /['"]|\$\$|--|\/\/|\/\*|;/)) { if (t ~ /[^ \t\r]/) start = 0; return }
    if (substr(t, 1, RSTART - 1) ~ /[^ \t\r]/) start = 0
    c = substr(t, RSTART, RLENGTH); t = substr(t, RSTART + RLENGTH)
    if (c == ";") start = 1
    else if (c == "--" || c == "//") return
    else if (c == "/*") state = "c"
    else { start = 0; state = c == "'" ? "s" : c == "\"" ? "d" : "$" }
  }
}
AWK;

    /**
     * @param  bool  $keepOwners  PostgreSQL archives: restore object owners and privileges. Off by default,
     *                            because roles from another host (for example RDS) usually do not exist here.
     * @param  string|null  $sqliteDatabase  SQLite: the database file to restore into, validated by the resource.
     * @param  bool  $restoreMysqlUsers  MySQL and MariaDB all-databases backups: also restore the system databases
     *                                   (users, passwords and privileges). Off by default, because the source
     *                                   passwords would replace the ones Coolify stores for this database.
     * @param  string|null  $postgresDatabase  PostgreSQL backups of one database: the database to restore into.
     *                                         Defaults to POSTGRES_DB of the container.
     * @param  bool  $createDatabase  Create $postgresDatabase when it does not exist.
     */
    public function buildRestoreCommand(object $resource, string $path, bool $dumpAll, bool $replaceExisting = false, bool $keepOwners = false, ?string $sqliteDatabase = null, bool $restoreMysqlUsers = false, ?string $postgresDatabase = null, bool $createDatabase = false): string
    {
        $script = match ($this->databaseType($resource)) {
            'postgresql' => $this->postgresqlPrelude($resource).($dumpAll ? $this->postgresqlDumpAll() : $this->postgresqlSingle($replaceExisting, $keepOwners, $postgresDatabase, $createDatabase)),
            'mysql' => $this->mysql('mysql', 'MYSQL', $dumpAll, $restoreMysqlUsers),
            'mariadb' => $this->mysql('mariadb', 'MARIADB', $dumpAll, $restoreMysqlUsers),
            'mongodb' => $this->mongodb($replaceExisting),
            'sqlite' => $this->sqlite($resource->databaseFilePath($sqliteDatabase)),
            'influxdb' => $this->influxdb(),
            'cassandra' => $this->cassandra(),
            default => throw new InvalidArgumentException('Database import is not supported for this database type.'),
        };

        return 'backup='.escapeshellarg($path)."\n".self::PRELUDE.$script;
    }

    /**
     * Prepares a backup inside the Coolify helper image. bz2, xz and single-file zip
     * backups are decompressed because database images do not ship those tools;
     * plain and gzip backups are moved unchanged. Exits non-zero on any failure.
     */
    public function buildNormalizeScript(string $source, string $target): string
    {
        $source = escapeshellarg($source);
        $target = escapeshellarg($target);

        return <<<SH
f={$source}
out={$target}
case "\$(head -c 6 "\$f" | od -An -tx1 | tr -d ' \\n')" in
  425a68*) bunzip2 -c "\$f" > "\$out" || { echo 'The bz2 backup cannot be decompressed.' >&2; exit 1; } ;;
  fd377a585a00) unxz -c "\$f" > "\$out" || { echo 'The xz backup cannot be decompressed.' >&2; exit 1; } ;;
  504b0304*)
    d=\$(mktemp -d) && unzip -q "\$f" -d "\$d" || { echo 'The zip backup cannot be extracted.' >&2; exit 1; }
    [ "\$(find "\$d" -type f | wc -l | tr -d ' ')" = 1 ] || { echo 'A zip backup must contain exactly one file.' >&2; exit 1; }
    mv "\$(find "\$d" -type f)" "\$out" ;;
  *) mv "\$f" "\$out" ;;
esac
SH;
    }

    public function buildPostgresRestoreScanScript(object $resource, string $path): ?string
    {
        if ($this->databaseType($resource) !== 'postgresql') {
            return null;
        }

        $escapedPath = escapeshellarg($path);

        // Token separator PostgreSQL treats as whitespace: real whitespace, a /* ... */
        // block comment (also nested or holding asterisks), or a -- comment through the
        // line end. The joined scan maps line ends to '~' (after it deletes every real
        // '~'), so a -- comment ends at the next '~'. Comment forms also match inside
        // string literals, which can only block more input, never less.
        $sep = '([[:space:]]|~|/\\*.*\\*/|--[^~]*~)';

        // A TO/FROM PROGRAM token pair anywhere (so it is also found inside DO blocks,
        // EXECUTE strings and function bodies), a server-side large-object import or
        // export, or ALTER SYSTEM. The pair is matched without the former (^|;) anchor
        // and [^;]* limit, which a ';' inside a string literal or dynamic SQL bypassed.
        $sqlPattern = "(from|to){$sep}+program|lo_(import|export){$sep}*\\(|alter{$sep}+system{$sep}+(set|reset)";
        // psql meta-commands that can run a shell command, anywhere on a line (a meta-command
        // may follow SQL without a ';'). An odd backslash run starts a meta-command; COPY data
        // writes a literal backslash as "\\", so its rows do not match. Blocked: \!, output
        // piped by \o/\out/\g/\gx/\w/\write, \copy ... program, \setenv and the editor commands,
        // the include commands (they run a file that \o or \copy wrote), and backquotes in the
        // arguments of a command. \n, \b, \v and \N are COPY escapes that psql does not know,
        // and psql does not expand backquotes for unknown commands.
        $psqlPattern = '(^|[^\\\\])(\\\\\\\\)*\\\\(!|(o|out|gx?|w|write)[[:space:]][^\\\\]*\||copy[[:space:]].*program|(setenv|e|edit|ef|ev|i|ir|include|include_relative)([[:space:]]|$)|([^nbv[:space:]\\\\]|[nbv][^[:space:]\\\\])[^[:space:]\\\\]*[[:space:]][^\\\\]*`)';
        $escapedSqlPattern = escapeshellarg($sqlPattern);
        $escapedPsqlPattern = escapeshellarg($psqlPattern);
        $contents = "{ gunzip -cf {$escapedPath} 2>/dev/null || cat {$escapedPath}; }";
        // Comments are no longer stripped: deleting the rest of a line on "--" also cut
        // inside string literals, which let "SELECT '--'; COPY ... PROGRAM" slip through.
        // A commented-out PROGRAM statement is now blocked too, which is the safer default.
        // Table data of COPY ... FROM stdin blocks is not scanned: it is data, not SQL, and ordinary
        // text such as "how to program" matched the patterns. pg_dump writes each block as the line
        // "COPY ... FROM stdin;", the rows, and the line "\.". When awk is missing or fails, the
        // scan receives a line that matches, so the restore is blocked.
        $withoutCopyData = static fn (string $source): string => "{ {$source} | LC_ALL=C awk ".escapeshellarg(self::POSTGRES_COPY_DATA_FILTER)." || echo '\\! from program'; }";
        $scan = static fn (string $source): string => $withoutCopyData($source)." | LC_ALL=C grep -Eiq {$escapedPsqlPattern} || ".$withoutCopyData($source)." | tr -d '~' | tr '\\n\\r' '~~' | LC_ALL=C grep -Eiq {$escapedSqlPattern}";
        $customScan = $scan('pg_restore -f - "$inspect" 2>/dev/null');
        $sqlScan = $scan($contents);
        $blockedProgram = 'echo \'Blocked PostgreSQL restore: the backup contains a COPY ... PROGRAM, psql shell command, lo_import/lo_export, or ALTER SYSTEM pattern. If you trust this dump, restore it from the database container terminal.\'; exit 1';
        $blockedInspect = 'echo \'Blocked PostgreSQL restore: unable to inspect custom archive.\'; exit 1';

        return <<<SH
command -v awk >/dev/null 2>&1 || { echo 'Blocked PostgreSQL restore: awk is required to scan the backup.'; exit 1; }
header=\$({$contents} | head -c 5)
tar_magic=\$({$contents} | head -c 262 | tail -c 5)
if [ "\$header" = 'PGDMP' ] || [ "\$tar_magic" = 'ustar' ]; then
  inspect=\$(mktemp)
  trap 'rm -f "\$inspect"' EXIT
  if ! {$contents} > "\$inspect"; then
    {$blockedInspect}
  fi
  if ! pg_restore -l "\$inspect" >/dev/null 2>&1; then
    {$blockedInspect}
  fi
  if {$customScan}; then
    {$blockedProgram}
  fi
elif {$sqlScan}; then
  {$blockedProgram}
fi
SH;
    }

    public function buildPostgresSafetyCommand(object $resource, string $container, string $path): ?string
    {
        $script = $this->buildPostgresRestoreScanScript($resource, $path);

        if ($script === null) {
            return null;
        }

        return 'docker exec '.$container.' sh -c '.escapeshellarg($script);
    }

    public function supports(object $resource): bool
    {
        return in_array($this->databaseType($resource), ['postgresql', 'mysql', 'mariadb', 'mongodb', 'sqlite', 'influxdb', 'cassandra'], true);
    }

    public function databaseType(object $resource): string
    {
        $class = $resource->getMorphClass();
        $type = ($resource instanceof ServiceDatabase || str_contains(strtolower($class), 'service'))
            ? strtolower($resource->databaseType())
            : strtolower($class);

        return match (true) {
            str_contains($type, 'postgres') => 'postgresql',
            str_contains($type, 'mariadb') => 'mariadb',
            str_contains($type, 'mysql') => 'mysql',
            str_contains($type, 'mongo') => 'mongodb',
            str_contains($type, 'sqlite') => 'sqlite',
            str_contains($type, 'influxdb') => 'influxdb',
            str_contains($type, 'cassandra') => 'cassandra',
            default => 'unsupported',
        };
    }

    /**
     * Sets the PostgreSQL user once (see PostgresUser) and defines the checks that run after the
     * backup format is accepted and before the first change. When no user variable is set,
     * "postgres" is a guess, so a failed connection must stop the restore with a clear error.
     */
    private function postgresqlPrelude(object $resource): string
    {
        $host = PostgresUser::clientHost($resource instanceof Model ? $resource->image : null);
        $hostExport = $host === null ? '' : 'export PGHOST='.escapeshellarg($host)."\n";

        return $hostExport.'pg_user='.PostgresUser::shellExpression()."\n".<<<'SH'
check_connection() {
  psql -U "$pg_user" -d template1 -Atc 'SELECT 1' >/dev/null 2>&1 || fail "Cannot connect to PostgreSQL as user \"$pg_user\". Set POSTGRES_USER on the database container to its superuser. Nothing was changed."
}
check_superuser() {
  [ "$(psql -U "$pg_user" -d template1 -Atc 'SELECT rolsuper FROM pg_roles WHERE rolname = current_user' 2>/dev/null)" = t ] || fail "Restoring all databases needs a PostgreSQL superuser, and \"$pg_user\" is not one or cannot connect. Set POSTGRES_USER on the database container to its superuser. Nothing was changed."
}

SH;
    }

    /**
     * pg_dump custom and tar archives are restored with pg_restore, SQL dumps with psql.
     * pg_restore cannot read gzip files, so both clients receive the backup on stdin.
     * SQL cannot replace single objects, so replacing recreates the target database.
     * Archives skip owners and privileges unless they are kept, because a single missing
     * role would roll back the whole single-transaction restore.
     */
    private function postgresqlSingle(bool $replaceExisting, bool $keepOwners, ?string $database, bool $createDatabase): string
    {
        $target = $this->postgresqlTarget($database, $createDatabase);
        // Every restore runs in one transaction, so a failure part-way rolls back and leaves the
        // current data as it was, also when --clean dropped objects first.
        $owners = $keepOwners ? '' : ' --no-owner --no-acl';
        $clean = $replaceExisting ? ' --clean --if-exists' : '';
        $suffix = bin2hex(random_bytes(16));
        $sqlRestore = $replaceExisting ? "\n  new=coolify_restore_new_{$suffix}\n  old=coolify_restore_old_{$suffix}\n".<<<'SH'

  check_target
  echo 'SQL backups cannot replace single objects. The backup is restored into a new database first; the current database is replaced only when that restore succeeds.'
  if ! existing=$(printf '%s\n' "SELECT 1 FROM pg_database WHERE datname IN (:'new', :'old');" | psql -v ON_ERROR_STOP=1 -At -v new="$new" -v old="$old" -U "$pg_user" -d template1); then
    fail 'The temporary database names could not be checked. Nothing was changed.'
  fi
  [ -z "$existing" ] || fail 'A temporary database name is already in use. Nothing was changed.'
  createdb -U "$pg_user" "$new" || exit 1
  if ! stream | psql -v ON_ERROR_STOP=1 --single-transaction -U "$pg_user" -d "$new"; then
    PGOPTIONS='-c client_min_messages=warning' dropdb --maintenance-db=template1 -U "$pg_user" --if-exists "$new"
    fail 'The SQL restore failed. The current database was not changed.'
  fi
  if ! printf '%s\n' "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = :'db' AND pid <> pg_backend_pid();" "SELECT format('ALTER DATABASE %I OWNER TO %I', :'new', pg_get_userbyid(datdba)) FROM pg_database WHERE datname = :'db' \gexec" 'ALTER DATABASE :"db" RENAME TO :"old";' 'ALTER DATABASE :"new" RENAME TO :"db";' | psql -v ON_ERROR_STOP=1 -v db="$db" -v old="$old" -v new="$new" -U "$pg_user" -d template1 >/dev/null; then
    # Undo a half-done swap: the current database keeps its name and data.
    printf '%s\n' 'ALTER DATABASE :"old" RENAME TO :"db";' | psql -v db="$db" -v old="$old" -U "$pg_user" -d template1 >/dev/null 2>&1
    PGOPTIONS='-c client_min_messages=warning' dropdb --maintenance-db=template1 -U "$pg_user" --if-exists "$new"
    fail 'The current database is in use and could not be replaced. Nothing was changed.'
  fi
  PGOPTIONS='-c client_min_messages=warning' dropdb --maintenance-db=template1 -U "$pg_user" --if-exists "$old" || exit 1
SH : <<<'SH'

  check_target
  stream | psql -v ON_ERROR_STOP=1 --single-transaction -U "$pg_user" -d "$db"
SH;

        return <<<SH
{$target}
if [ "\$(stream | head -c 5)" = PGDMP ] || is_tar; then
  check_target
  stream | pg_restore --exit-on-error --single-transaction{$owners}{$clean} -U "\$pg_user" -d "\$db"
elif ! is_text; then
  fail 'Unsupported PostgreSQL backup format. Use a pg_dump archive (custom or tar format) or an SQL file.'
elif stream | head -c 4096 | grep -q 'PostgreSQL database cluster dump'; then
  fail 'This backup contains all databases. Select "Backup contains all databases" to restore it.'
else{$sqlRestore}
fi
SH;
    }

    /**
     * Sets the database of a single-database restore and defines the check that runs after the
     * backup format is accepted and before the first change.
     */
    private function postgresqlTarget(?string $database, bool $createDatabase): string
    {
        if ($database === null) {
            return <<<'SH'
db=${POSTGRES_DB:-$pg_user}
check_target() { check_connection; }
SH;
        }
        if (! ValidationPatterns::isValidPostgresRestoreDatabase($database)) {
            throw new InvalidArgumentException('The PostgreSQL database name is invalid.');
        }

        $missing = $createDatabase
            ? 'createdb -U "$pg_user" "$db" || fail "The database \"$db\" could not be created. Nothing was changed."'
            : 'fail "The database \"$db\" does not exist. Create it first, or select the option to create it. Nothing was changed."';

        return 'db='.escapeshellarg($database)."\n".<<<SH
check_target() {
  check_connection
  if ! existing=\$(printf '%s\\n' "SELECT 1 FROM pg_database WHERE datname = :'db';" | psql -v ON_ERROR_STOP=1 -At -v db="\$db" -U "\$pg_user" -d template1); then
    fail 'The database could not be checked. Nothing was changed.'
  fi
  [ -n "\$existing" ] || {$missing}
}
SH;
    }

    /**
     * Checks the backup format before any database is dropped, then recreates the
     * target database and restores archives with pg_restore and SQL with psql.
     * The restore must not stop on the first error: a pg_dumpall dump always creates the
     * superuser role (and creates the target database) that already exist here, and an
     * archive with owners references roles this server may not have. Stopping there would
     * leave the server without the databases that were just dropped.
     * pg_dumpall does not create the postgres database (it expects it to exist), so it is
     * recreated too when POSTGRES_DB names another database.
     */
    private function postgresqlDumpAll(): string
    {
        return <<<'SH'
db=${POSTGRES_DB:-$pg_user}
if [ "$(stream | head -c 5)" = PGDMP ] || is_tar; then
  kind=archive
  stream | pg_restore -l >/dev/null 2>&1 || fail 'pg_restore cannot read this backup archive. Nothing was changed.'
elif is_text; then
  kind=sql
else
  fail 'Unsupported PostgreSQL backup format. Use a pg_dump archive (custom or tar format) or an SQL file. Nothing was changed.'
fi
check_superuser
psql -U "$pg_user" -d template1 -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname IS NOT NULL AND pid <> pg_backend_pid()" || exit 1
psql -U "$pg_user" -d template1 -t -c "SELECT datname FROM pg_database WHERE NOT datistemplate" | xargs -I {} dropdb -U "$pg_user" --maintenance-db=template1 --if-exists {} || exit 1
createdb -U "$pg_user" "$db" || exit 1
[ "$db" = postgres ] || createdb -U "$pg_user" postgres || exit 1
if [ "$kind" = archive ]; then
  stream | pg_restore -U "$pg_user" -d "$db"
else
  stream | psql -U "$pg_user" -d "$db"
fi
SH;
    }

    /**
     * MySQL and MariaDB restore SQL dumps. A tar backup must wrap exactly one dump.
     * The all-databases mode checks the backup before it drops any database and skips
     * the system databases unless their users and privileges are restored as well.
     * The client runs the dump with its client commands disabled: --sandbox on MariaDB
     * (10.5.25, 10.6.18, 10.11.8, 11.4.2 and later), --commands=FALSE on MySQL (8.0.43, 8.4.6,
     * 9.4.0 and later). Older clients do not know these options, so a dump with a client
     * command that runs a shell command or uses a file is refused on every client.
     */
    private function mysql(string $binary, string $prefix, bool $dumpAll, bool $restoreMysqlUsers = false): string
    {
        $commandPattern = escapeshellarg(self::MYSQL_CLIENT_COMMAND_PATTERN);
        $namedCommandPattern = escapeshellarg(self::MYSQL_NAMED_CLIENT_COMMAND_PATTERN);
        // MariaDB images also read the MYSQL_ variables, and some service images (for example
        // linuxserver.io) set only those.
        $variables = $prefix === 'MYSQL' ? '' : implode('', array_map(
            fn (string $name): string => ": \"\${{$prefix}_{$name}:=\${MYSQL_{$name}:-}}\"\n",
            ['USER', 'PASSWORD', 'DATABASE', 'ROOT_PASSWORD'],
        ));
        $preflight = $variables.<<<SH
if is_tar; then
  extract_tar
  use_single_tar_member || fail 'A tar backup must contain exactly one SQL dump. Nothing was changed.'
fi
is_text || fail 'Unsupported backup format. Use an SQL dump. Nothing was changed.'
if stream | LC_ALL=C grep -Eq {$commandPattern} || stream | LC_ALL=C grep -Eiq {$namedCommandPattern}; then
  fail 'Blocked restore: the backup contains a {$binary} client command (system, tee, pager, edit or source). If you trust this dump, restore it from the database container terminal. Nothing was changed.'
fi

SH;
        $clientSafety = <<<SH
client_safety=
if {$binary} --help 2>/dev/null | grep -q -e '--sandbox'; then
  client_safety=--sandbox
elif {$binary} --help 2>/dev/null | grep -q -e '--commands'; then
  client_safety=--commands=FALSE
fi

SH;

        // linuxserver.io images keep root@localhost without a password next to root@% with
        // the root password, so root without a password is used when only that login works.
        $rootLogin = '-u root ${root_password:+"-p$root_password"}';
        $root = "{$binary} {$rootLogin}";
        $selectRootLogin = <<<SH
root_password=\${{$prefix}_ROOT_PASSWORD:-}
if ! {$root} -N -e 'SELECT 1' >/dev/null 2>&1 && {$binary} -u root -N -e 'SELECT 1' >/dev/null 2>&1; then
  root_password=
fi

SH;
        $database = "\${{$prefix}_DATABASE:-default}";

        if (! $dumpAll) {
            // Service images without an application user (no MYSQL_USER) restore as root.
            return $preflight.$clientSafety.<<<SH
if [ "$(stream | grep -c '^USE `')" -gt 1 ]; then
  fail 'This backup contains more than one database. Select "Backup contains all databases" to restore it. Nothing was changed.'
fi
if [ -n "\${{$prefix}_USER:-}" ]; then
  stream | {$binary} \$client_safety -u \${$prefix}_USER -p\${$prefix}_PASSWORD \${$prefix}_DATABASE
  exit \$?
fi
{$selectRootLogin}stream | {$binary} \$client_safety {$rootLogin} \${$prefix}_DATABASE
SH;
        }

        if ($restoreMysqlUsers) {
            $source = 'stream';
        } else {
            // Without pipefail a failing filter would feed an empty restore, so it ends the
            // input with an invalid statement and the client fails instead.
            $source = '{ stream | awk '.escapeshellarg(self::MYSQL_SYSTEM_DATABASE_FILTER)." || echo 'Coolify could not filter the system databases of the backup;'; }";
            $statements = escapeshellarg(self::MYSQL_STATEMENT_FILTER);
            $accountChangePattern = escapeshellarg($this->mysqlAccountChangePattern());
            $preflight .= <<<SH
command -v awk >/dev/null 2>&1 || fail 'awk is required to skip the system databases of the backup. Nothing was changed.'
if {$source} | LC_ALL=C awk {$statements} | LC_ALL=C grep -Eiq {$accountChangePattern}; then
  fail 'Blocked restore: the backup changes users, passwords, or privileges outside the system databases. Turn on "Restore users and privileges" to restore them. Nothing was changed.'
fi

SH;
        }

        return $preflight.$clientSafety.$selectRootLogin.<<<SH
for pid in \$({$root} -N -e "SELECT id FROM information_schema.processlist WHERE user != 'root';"); do {$root} -e "KILL \$pid" 2>/dev/null || true; done
{$root} -N -e "SELECT CONCAT('DROP DATABASE IF EXISTS \\`',schema_name,'\\`;') FROM information_schema.schemata WHERE schema_name NOT IN ('information_schema','mysql','performance_schema','sys');" | {$root} || exit 1
{$root} -e "CREATE DATABASE IF NOT EXISTS \\`{$database}\\`;" || exit 1
{$source} | {$binary} \$client_safety {$rootLogin} {$database}
SH;
    }

    /**
     * Matches a statement (one line of MYSQL_STATEMENT_FILTER) that the system database filter
     * keeps but that still changes users, passwords or privileges: an account statement
     * (GRANT, REVOKE, CREATE/ALTER/DROP/RENAME USER or ROLE, SET PASSWORD, SET DEFAULT ROLE),
     * a USE of a system database, or a user or privilege table of the mysql database named
     * with its schema.
     */
    private function mysqlAccountChangePattern(): string
    {
        $end = '([^a-z0-9_$]|$)';
        $account = "^[[:space:]]*(grant|revoke|(create([[:space:]]+or[[:space:]]+replace)?|alter|drop|rename)[[:space:]]+(user|role)|set[[:space:]]+(password|default[[:space:]]+role)){$end}";
        $use = "^[[:space:]]*use[[:space:]]+[`\"]?(mysql|sys|performance_schema|information_schema)([`\"]|{$end})";
        $table = "(^|[^a-z0-9_$.])[`\"]?mysql[`\"]?[[:space:]]*[.][[:space:]]*[`\"]?(user|global_priv|db|tables_priv|columns_priv|procs_priv|proxies_priv|roles_mapping|role_edges|default_roles|password_history|global_grants){$end}";

        return "{$account}|{$use}|{$table}";
    }

    /**
     * MongoDB restores mongodump archives (plain or gzip) and dump directories packed
     * as tar. Replacing existing data drops each restored collection first.
     */
    private function mongodb(bool $replaceExisting): string
    {
        $drop = $replaceExisting ? ' --drop' : '';

        return <<<SH
restore() { mongorestore --authenticationDatabase=admin --username \$MONGO_INITDB_ROOT_USERNAME --password \$MONGO_INITDB_ROOT_PASSWORD --uri mongodb://localhost:27017{$drop} "\$@"; }
if is_tar; then
  extract_tar
  if ! use_single_tar_member; then
    bson=\$(find "\$work" -type f \\( -name '*.bson' -o -name '*.bson.gz' \\) | head -n 1)
    [ -n "\$bson" ] || fail 'The tar backup does not contain a mongodump directory. Nothing was changed.'
    root=\$(dirname "\$(dirname "\$bson")")
    if find "\$root" -type f -name '*.bson.gz' | grep -q .; then restore --gzip --dir="\$root"; else restore --dir="\$root"; fi
    exit \$?
  fi
fi
[ "\$(header 4)" = 6de29981 ] || fail 'Unsupported MongoDB backup format. Use a mongodump archive or a dump directory packed as tar. Single .bson files are not supported. Nothing was changed.'
if is_gzip; then restore --gzip --archive="\$backup"; else restore --archive="\$backup"; fi
SH;
    }

    /**
     * SQLite restores a plain or gzip-compressed database file into the selected database
     * file with .restore, which replaces its contents. SQLite reads an empty file (for
     * example from a failed dump) as an empty database, so only real database files are restored.
     */
    private function sqlite(string $file): string
    {
        $file = escapeshellarg($file);

        return <<<SH
stream > "\$backup.db" || fail 'The backup cannot be read. Nothing was changed.'
[ "\$(head -c 15 "\$backup.db")" = 'SQLite format 3' ] || { rm -f "\$backup.db"; fail 'The backup is not a SQLite database. Nothing was changed.'; }
sqlite3 -bail {$file} '.timeout 10000' ".restore \$backup.db"; status=\$?; rm -f "\$backup.db"; exit \$status
SH;
    }

    /**
     * InfluxDB restores a tar or tar.gz of an `influx backup` directory with one bucket (or the
     * configured bucket) into a temporary bucket first. Only after that succeeds is the current
     * bucket deleted and the temporary bucket renamed, so a failed restore changes nothing.
     * Credentials come from the DOCKER_INFLUXDB_INIT_* variables of the container.
     */
    private function influxdb(): string
    {
        return <<<'SH'
cli() { influx "$@" --host http://127.0.0.1:8086 --token "$DOCKER_INFLUXDB_INIT_ADMIN_TOKEN"; }
bucket="$DOCKER_INFLUXDB_INIT_BUCKET"
org="$DOCKER_INFLUXDB_INIT_ORG"
is_tar || fail 'Unsupported InfluxDB backup format. Use an influx backup directory packed as tar or tar.gz. Nothing was changed.'
extract_tar
manifest=$(find "$work" -type f -name '*.manifest' | head -n 1)
[ -n "$manifest" ] || fail 'The tar backup does not contain an influx backup directory. Nothing was changed.'
names=$(grep -o '"bucketName": *"[^"]*"' "$manifest" | sed 's/.*"\([^"]*\)"$/\1/' | sort -u)
if [ "$(printf '%s\n' "$names" | grep -c .)" = 1 ]; then
  source="$names"
elif printf '%s\n' "$names" | grep -qx "$bucket"; then
  source="$bucket"
else
  fail "The backup contains more than one bucket and none is named $bucket. Nothing was changed."
fi
source_org=$(grep -o '"organizationName": *"[^"]*"' "$manifest" | head -n 1 | sed 's/.*"\([^"]*\)"$/\1/')
staging="$bucket-restore-$$"
cli restore "$(dirname "$manifest")" --bucket "$source" --org "$source_org" --new-bucket "$staging" --new-org "$org" || {
  cli bucket delete --name "$staging" --org "$org" >/dev/null 2>&1
  fail 'The restore failed. Nothing was changed.'
}
staging_id=$(cli bucket list --name "$staging" --org "$org" --hide-headers | awk '{print $1}')
[ -n "$staging_id" ] || fail "The data was restored into bucket $staging, but Coolify cannot find it."
if cli bucket list --name "$bucket" --org "$org" >/dev/null 2>&1; then
  cli bucket delete --name "$bucket" --org "$org" >/dev/null || fail "The data was restored into bucket $staging, but bucket $bucket cannot be deleted."
fi
cli bucket update --id "$staging_id" --name "$bucket" >/dev/null || fail "The data was restored into bucket $staging, but it cannot be renamed to $bucket."
echo "Restored bucket $source into $bucket."
SH;
    }

    /**
     * Cassandra restores a Coolify Cassandra backup: a tar or tar.gz with schema.cql and
     * data/<keyspace>/<table>/ SSTables. Every check runs before the first change, and a backup
     * with a symbolic link is refused, because the restore must not follow it out of the backup.
     * Then each keyspace of schema.cql is dropped (Cassandra keeps an automatic snapshot of it), the schema
     * is created again, and `nodetool import` loads the SSTables of each table. Names use Cassandra's
     * limits: 48 characters for a keyspace, 222 for a table. Credentials come from the CASSANDRA_*
     * variables of the container.
     */
    private function cassandra(): string
    {
        return 'keyspace_filter='.escapeshellarg(self::CASSANDRA_KEYSPACE_FILTER)."\n".<<<'SH'
cq() {
  cqlsh -u "$CASSANDRA_USER" -p "$CASSANDRA_PASSWORD" "$@" 2> "$work/cqlsh.err"; status=$?
  grep -v -e '^Warning: Using a password' -e '^Recommendation: use the credentials' -e '^$' "$work/cqlsh.err" >&2
  return $status
}
valid_name() { printf '%s' "$1" | grep -Eq "^[A-Za-z0-9_]{1,$2}\$"; }
is_tar || fail 'Unsupported Cassandra backup format. Use a Coolify Cassandra backup: a tar.gz with schema.cql and a data directory. Nothing was changed.'
extract_tar
[ -z "$(find "$work" -type l | head -n 1)" ] || fail 'The backup contains a symbolic link. Nothing was changed.'
schema=$(find "$work" -maxdepth 2 -type f -name schema.cql | head -n 1)
[ -n "$schema" ] || fail 'The backup does not contain schema.cql. Nothing was changed.'
root=$(dirname "$schema")
[ -d "$root/data" ] || fail 'The backup does not contain a data directory. Nothing was changed.'
keyspaces=$(LC_ALL=C awk "$keyspace_filter" "$schema"); status=$?
[ "$status" != 2 ] || fail "schema.cql may only create keyspaces, and tables, types, indexes, views, functions and aggregates in them. It contains this statement: $keyspaces Nothing was changed."
[ "$status" = 0 ] || fail 'schema.cql cannot be read: it has an unterminated string or comment. Nothing was changed.'
[ -n "$keyspaces" ] || fail 'schema.cql does not create a keyspace. Nothing was changed.'
for ks in $keyspaces; do
  valid_name "$ks" 48 || fail "The backup contains the invalid keyspace name $ks. Nothing was changed."
  case "$ks" in system|system_schema|system_auth|system_distributed|system_traces|system_views|system_virtual_schema|system_cluster_metadata|system_accord|system_accord_debug) fail "The backup contains the system keyspace $ks. Nothing was changed." ;; esac
done
for dir in "$root"/data/*/*; do
  [ -d "$dir" ] || continue
  table=${dir##*/}; ks_dir=${dir%/*}; ks=${ks_dir##*/}
  valid_name "$table" 222 || fail "The backup contains the invalid table name $table. Nothing was changed."
  printf '%s\n' $keyspaces | grep -qx "$ks" || fail "The backup has data for keyspace $ks, but schema.cql does not create it. Nothing was changed."
done
cq -e 'SELECT release_version FROM system.local' > /dev/null || fail 'Coolify cannot log in to Cassandra with the CASSANDRA_USER and CASSANDRA_PASSWORD of the container. Nothing was changed.'
chown -R cassandra:cassandra "$work" || fail 'The backup files cannot be given to the cassandra user. Nothing was changed.'
for ks in $keyspaces; do
  cq -e "DROP KEYSPACE IF EXISTS \"$ks\"" || fail "Keyspace $ks cannot be dropped."
  echo "Dropped keyspace $ks."
done
cq -f "$schema" || fail 'The schema of the backup cannot be created.'
for dir in "$root"/data/*/*; do
  [ -d "$dir" ] || continue
  table=${dir##*/}; ks_dir=${dir%/*}; ks=${ks_dir##*/}
  rm -f "$dir/manifest.json" "$dir/schema.cql"
  nodetool import "$ks" "$table" "$dir" || fail "The data of $ks.$table cannot be imported."
  echo "Imported $ks.$table."
done
echo "Restored keyspaces:" $keyspaces
SH;
    }
}
