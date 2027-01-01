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