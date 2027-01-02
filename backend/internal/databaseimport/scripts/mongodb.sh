restore() { mongorestore --authenticationDatabase=admin --username $MONGO_INITDB_ROOT_USERNAME --password $MONGO_INITDB_ROOT_PASSWORD --uri mongodb://localhost:27017{{drop}} "$@"; }
if is_tar; then
  extract_tar
  if ! use_single_tar_member; then
    bson=$(find "$work" -type f \( -name '*.bson' -o -name '*.bson.gz' \) | head -n 1)
    [ -n "$bson" ] || fail 'The tar backup does not contain a mongodump directory. Nothing was changed.'
    root=$(dirname "$(dirname "$bson")")
    if find "$root" -type f -name '*.bson.gz' | grep -q .; then restore --gzip --dir="$root"; else restore --dir="$root"; fi
    exit $?
  fi
fi
[ "$(header 4)" = 6de29981 ] || fail 'Unsupported MongoDB backup format. Use a mongodump archive or a dump directory packed as tar. Single .bson files are not supported. Nothing was changed.'
if is_gzip; then restore --gzip --archive="$backup"; else restore --archive="$backup"; fi