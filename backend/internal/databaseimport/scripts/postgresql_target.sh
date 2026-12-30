db={{database}}
check_target() {
  check_connection
  if ! existing=$(printf '%s\n' "SELECT 1 FROM pg_database WHERE datname = :'db';" | psql -v ON_ERROR_STOP=1 -At -v db="$db" -U "$pg_user" -d template1); then
    fail 'The database could not be checked. Nothing was changed.'
  fi
  [ -n "$existing" ] || {{missing}}
}