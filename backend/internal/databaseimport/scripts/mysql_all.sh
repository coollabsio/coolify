if is_tar; then
  extract_tar
  use_single_tar_member || fail 'A tar backup must contain exactly one SQL dump. Nothing was changed.'
fi
is_text || fail 'Unsupported backup format. Use an SQL dump. Nothing was changed.'
if stream | LC_ALL=C grep -Eq '(^|[^\\])(\\\\)*\\[!TPe.]' || stream | LC_ALL=C grep -Eiq '^[[:space:]]*(system|tee|pager|edit|source)([[:space:]]|;|$)'; then
  fail 'Blocked restore: the backup contains a {{binary}} client command (system, tee, pager, edit or source). If you trust this dump, restore it from the database container terminal. Nothing was changed.'
fi
command -v awk >/dev/null 2>&1 || fail 'awk is required to skip the system databases of the backup. Nothing was changed.'
if { stream | awk {{mysql_databases.awk}} || echo 'Coolify could not filter the system databases of the backup;'; } | LC_ALL=C awk {{mysql_statements.awk}} | LC_ALL=C grep -Eiq '^[[:space:]]*(grant|revoke|(create([[:space:]]+or[[:space:]]+replace)?|alter|drop|rename)[[:space:]]+(user|role)|set[[:space:]]+(password|default[[:space:]]+role))([^a-z0-9_$]|$)|^[[:space:]]*use[[:space:]]+[`"]?(mysql|sys|performance_schema|information_schema)([`"]|([^a-z0-9_$]|$))|(^|[^a-z0-9_$.])[`"]?mysql[`"]?[[:space:]]*[.][[:space:]]*[`"]?(user|global_priv|db|tables_priv|columns_priv|procs_priv|proxies_priv|roles_mapping|role_edges|default_roles|password_history|global_grants)([^a-z0-9_$]|$)'; then
  fail 'Blocked restore: the backup changes users, passwords, or privileges outside the system databases. Turn on "Restore users and privileges" to restore them. Nothing was changed.'
fi
client_safety=
if {{binary}} --help 2>/dev/null | grep -q -e '--sandbox'; then
  client_safety=--sandbox
elif {{binary}} --help 2>/dev/null | grep -q -e '--commands'; then
  client_safety=--commands=FALSE
fi
root_password=${{{prefix}}_ROOT_PASSWORD:-}
if ! {{binary}} -u root ${root_password:+"-p$root_password"} -N -e 'SELECT 1' >/dev/null 2>&1 && {{binary}} -u root -N -e 'SELECT 1' >/dev/null 2>&1; then
  root_password=
fi
for pid in $({{binary}} -u root ${root_password:+"-p$root_password"} -N -e "SELECT id FROM information_schema.processlist WHERE user != 'root';"); do {{binary}} -u root ${root_password:+"-p$root_password"} -e "KILL $pid" 2>/dev/null || true; done
{{binary}} -u root ${root_password:+"-p$root_password"} -N -e "SELECT CONCAT('DROP DATABASE IF EXISTS \`',schema_name,'\`;') FROM information_schema.schemata WHERE schema_name NOT IN ('information_schema','mysql','performance_schema','sys');" | {{binary}} -u root ${root_password:+"-p$root_password"} || exit 1
{{binary}} -u root ${root_password:+"-p$root_password"} -e "CREATE DATABASE IF NOT EXISTS \`${{{prefix}}_DATABASE:-default}\`;" || exit 1
{ stream | awk {{mysql_databases.awk}} || echo 'Coolify could not filter the system databases of the backup;'; } | {{binary}} $client_safety -u root ${root_password:+"-p$root_password"} ${{{prefix}}_DATABASE:-default}