{{target}}
if [ "$(stream | head -c 5)" = PGDMP ] || is_tar; then
  check_target
  stream | pg_restore --exit-on-error --single-transaction{{owners}} -U "$pg_user" -d "$db"
elif ! is_text; then
  fail 'Unsupported PostgreSQL backup format. Use a pg_dump archive (custom or tar format) or an SQL file.'
elif stream | head -c 4096 | grep -q 'PostgreSQL database cluster dump'; then
  fail 'This backup contains all databases. Select "Backup contains all databases" to restore it.'
else
  check_target
  stream | psql -v ON_ERROR_STOP=1 --single-transaction -U "$pg_user" -d "$db"
fi