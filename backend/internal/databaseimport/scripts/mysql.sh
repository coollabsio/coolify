if is_tar; then
  extract_tar
  use_single_tar_member || fail 'A tar backup must contain exactly one SQL dump. Nothing was changed.'
fi
is_text || fail 'Unsupported backup format. Use an SQL dump. Nothing was changed.'
if stream | LC_ALL=C grep -Eq '(^|[^\\])(\\\\)*\\[!TPe.]' || stream | LC_ALL=C grep -Eiq '^[[:space:]]*(system|tee|pager|edit|source)([[:space:]]|;|$)'; then
  fail 'Blocked restore: the backup contains a {{binary}} client command (system, tee, pager, edit or source). If you trust this dump, restore it from the database container terminal. Nothing was changed.'
fi
client_safety=
if {{binary}} --help 2>/dev/null | grep -q -e '--sandbox'; then
  client_safety=--sandbox
elif {{binary}} --help 2>/dev/null | grep -q -e '--commands'; then
  client_safety=--commands=FALSE
fi
if [ "$(stream | grep -c '^USE `')" -gt 1 ]; then
  fail 'This backup contains more than one database. Select "Backup contains all databases" to restore it. Nothing was changed.'
fi
if [ -n "${{{prefix}}_USER:-}" ]; then
  stream | {{binary}} $client_safety -u ${{prefix}}_USER -p${{prefix}}_PASSWORD ${{prefix}}_DATABASE
  exit $?
fi
root_password=${{{prefix}}_ROOT_PASSWORD:-}
if ! {{binary}} -u root ${root_password:+"-p$root_password"} -N -e 'SELECT 1' >/dev/null 2>&1 && {{binary}} -u root -N -e 'SELECT 1' >/dev/null 2>&1; then
  root_password=
fi
stream | {{binary}} $client_safety -u root ${root_password:+"-p$root_password"} ${{prefix}}_DATABASE