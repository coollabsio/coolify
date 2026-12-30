set -eu
ca="$(mktemp)"
trap 'rm -f "$ca"' EXIT
printf '%s' @@certificate@@ | base64 -d > "$ca"
if curl -sS -o /dev/null --connect-timeout 10 --max-time 15 --cacert "$ca" @@url@@ 2>&1; then echo flux-tls-ok; fi