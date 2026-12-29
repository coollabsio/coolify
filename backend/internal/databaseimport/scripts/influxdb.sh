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