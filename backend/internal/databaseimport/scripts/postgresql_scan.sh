command -v awk >/dev/null 2>&1 || { echo 'Blocked PostgreSQL restore: awk is required to scan the backup.'; exit 1; }
header=$({ gunzip -cf {{path}} 2>/dev/null || cat {{path}}; } | head -c 5)
tar_magic=$({ gunzip -cf {{path}} 2>/dev/null || cat {{path}}; } | head -c 262 | tail -c 5)
if [ "$header" = 'PGDMP' ] || [ "$tar_magic" = 'ustar' ]; then
  inspect=$(mktemp)
  trap 'rm -f "$inspect"' EXIT
  if ! { gunzip -cf {{path}} 2>/dev/null || cat {{path}}; } > "$inspect"; then
    echo 'Blocked PostgreSQL restore: unable to inspect custom archive.'; exit 1
  fi
  if ! pg_restore -l "$inspect" >/dev/null 2>&1; then
    echo 'Blocked PostgreSQL restore: unable to inspect custom archive.'; exit 1
  fi
  if { pg_restore -f - "$inspect" 2>/dev/null | LC_ALL=C awk {{postgresql_data.awk}} || echo '\! from program'; } | LC_ALL=C grep -Eiq '(^|[^\\])(\\\\)*\\(!|(o|out|gx?|w|write)[[:space:]][^\\]*\||copy[[:space:]].*program|(setenv|e|edit|ef|ev|i|ir|include|include_relative)([[:space:]]|$)|([^nbv[:space:]\\]|[nbv][^[:space:]\\])[^[:space:]\\]*[[:space:]][^\\]*`)' || { pg_restore -f - "$inspect" 2>/dev/null | LC_ALL=C awk {{postgresql_data.awk}} || echo '\! from program'; } | tr -d '~' | tr '\n\r' '~~' | LC_ALL=C grep -Eiq '(from|to)([[:space:]]|~|/\*.*\*/|--[^~]*~)+program|lo_(import|export)([[:space:]]|~|/\*.*\*/|--[^~]*~)*\(|alter([[:space:]]|~|/\*.*\*/|--[^~]*~)+system([[:space:]]|~|/\*.*\*/|--[^~]*~)+(set|reset)'; then
    echo 'Blocked PostgreSQL restore: the backup contains a COPY ... PROGRAM, psql shell command, lo_import/lo_export, or ALTER SYSTEM pattern. If you trust this dump, restore it from the database container terminal.'; exit 1
  fi
elif { { gunzip -cf {{path}} 2>/dev/null || cat {{path}}; } | LC_ALL=C awk {{postgresql_data.awk}} || echo '\! from program'; } | LC_ALL=C grep -Eiq '(^|[^\\])(\\\\)*\\(!|(o|out|gx?|w|write)[[:space:]][^\\]*\||copy[[:space:]].*program|(setenv|e|edit|ef|ev|i|ir|include|include_relative)([[:space:]]|$)|([^nbv[:space:]\\]|[nbv][^[:space:]\\])[^[:space:]\\]*[[:space:]][^\\]*`)' || { { gunzip -cf {{path}} 2>/dev/null || cat {{path}}; } | LC_ALL=C awk {{postgresql_data.awk}} || echo '\! from program'; } | tr -d '~' | tr '\n\r' '~~' | LC_ALL=C grep -Eiq '(from|to)([[:space:]]|~|/\*.*\*/|--[^~]*~)+program|lo_(import|export)([[:space:]]|~|/\*.*\*/|--[^~]*~)*\(|alter([[:space:]]|~|/\*.*\*/|--[^~]*~)+system([[:space:]]|~|/\*.*\*/|--[^~]*~)+(set|reset)'; then
  echo 'Blocked PostgreSQL restore: the backup contains a COPY ... PROGRAM, psql shell command, lo_import/lo_export, or ALTER SYSTEM pattern. If you trust this dump, restore it from the database container terminal.'; exit 1
fi