data { if ($0 == "\\." || $0 == "\\.\r") data = 0; next }
{ print }
unsure { next }
/[\200-\377][\\'"$*\/:-]/ { unsure = 1; next }
{
  top = state == ""; copies = 0; commented = 0
  lex($0)
  if (copies && !unsure) {
    if (top && copies == 1 && !commented && state == "" && $0 ~ /^COPY .* FROM stdin;$/) data = 1
    else unsure = 1
  }
}
function lex(line,   i, tok) {
  while (line != "") {
    if (state == "c") {
      if (!match(line, /\/\*|\*\//)) return
      if (substr(line, RSTART, 1) == "/") depth++
      else if (--depth == 0) state = ""
      line = substr(line, RSTART + 2)
    } else if (state == "q") {
      if (!match(line, /\\*'/)) return
      if (RLENGTH % 2 == 0) { unsure = 1; return }
      state = ""; line = substr(line, RSTART + RLENGTH)
    } else if (state == "d" || state == "$") {
      tok = state == "d" ? "\"" : tag
      if (!(i = index(line, tok))) return
      state = ""; line = substr(line, i + length(tok))
    } else {
      if (!match(line, /--|\/\*|['"$:\\]|[A-Za-z_\200-\377][A-Za-z0-9_$\200-\377]*/)) return
      tok = substr(line, RSTART, RLENGTH); line = substr(line, RSTART + RLENGTH)
      if (tok == "--") { commented = 1; return }
      if (tok == "/*") { commented = 1; state = "c"; depth = 1 }
      else if (tok == "'") state = "q"
      else if (tok == "\"") state = "d"
      else if (tok == "$") {
        if (match(line, /^([A-Za-z_\200-\377][A-Za-z0-9_\200-\377]*)?\$/)) { state = "$"; tag = "$" substr(line, 1, RLENGTH); line = substr(line, RLENGTH + 1) }
      } else if (tok == ":") {
        if (substr(line, 1, 1) == ":") line = substr(line, 2)
        else if (line ~ /^[A-Za-z0-9_\200-\377'"]/) { unsure = 1; return }
      } else if (tok == "\\") {
        if (line ~ /^[;:]/) line = substr(line, 2)
        else { if (!(line ~ /^(connect|c|restrict|unrestrict)([ \t]|$)/ && !index(line, "\\"))) unsure = 1; return }
      } else if (tolower(tok) == "copy") copies++
    }
  }
}