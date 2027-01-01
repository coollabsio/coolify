function emit(t,   r, k) {
  if (dl != ";") { r = ""; while ((k = index(t, dl)) > 0) { r = r substr(t, 1, k - 1) ";"; t = substr(t, k + length(dl)) } t = r t }
  gsub(/;/, "\n", t)
  printf "%s", t
}
function lex(t,   c) {
  while (t != "") {
    if (st == "l") { return }
    if (st == "c") { if (!match(t, /\*\//)) { return } t = substr(t, RSTART + 2); st = ""; emit(" "); continue }
    if (st == "b") { if (!match(t, /`/)) { emit(t); return } emit(substr(t, 1, RSTART)); t = substr(t, RSTART + 1); st = ""; continue }
    if (st == "d") {
      if (!match(t, /["\\]/)) { emit(t); return }
      if (substr(t, RSTART, 1) == "\\") { emit(substr(t, 1, RSTART + 1)); t = substr(t, RSTART + 2); continue }
      emit(substr(t, 1, RSTART)); t = substr(t, RSTART + 1); st = ""; continue
    }
    if (!match(t, /["`#\\]|--|\/\*|\*\//)) { emit(t); return }
    emit(substr(t, 1, RSTART - 1)); c = substr(t, RSTART, RLENGTH); t = substr(t, RSTART + RLENGTH)
    if (c == "\"") { st = "d"; emit(c) }
    else if (c == "`") { st = "b"; emit(c) }
    else if (c == "#") { st = "l" }
    else if (c == "--") { if ((t == "" && eol) || t ~ /^[ \t\r\f\v]/) { st = "l" } else { emit(c) } }
    else if (c == "/*") { if (t ~ /^M?!/) { sub(/^M?![0-9]*/, "", t) } else { st = "c" } emit(" ") }
    else if (c == "*/") { emit(" ") }
    else {
      if (substr(t, 1, 1) == "d") { sub(/^d[ \t]*/, "", t); dl = t; sub(/[ \t].*$/, "", dl); t = substr(t, length(dl) + 1); if (dl == "") { dl = ";" } }
      else { t = substr(t, 2) }
      emit(";")
    }
  }
}
BEGIN { dl = ";" }
{
  if (st == "l") { st = "" }
  if (st == "" && tolower($0) ~ /^[ \t]*delimiter[ \t]/) {
    dl = $0; sub(/^[ \t]*[^ \t]+[ \t]+/, "", dl); sub(/[ \t].*$/, "", dl); if (dl == "") { dl = ";" }
    printf "\n"; next
  }
  n = split($0, p, "'")
  for (i = 1; i <= n; i++) {
    eol = i == n
    if (i > 1) {
      if (st == "s") { if (!esc) { st = ""; emit("''") } }
      else if (st == "") { st = "s" }
      else { p[i] = "'" p[i] }
    }
    if (st == "s") { esc = match(p[i], /\\+$/) && RLENGTH % 2 } else { lex(p[i]) }
  }
  esc = 0
  printf " "
}
END { printf "\n" }