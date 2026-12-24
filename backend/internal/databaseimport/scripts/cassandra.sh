keyspace_filter={{cassandra_keyspaces.awk}}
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