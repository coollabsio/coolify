op=__OPERATION_PATH__
info() {
  pp=; st=
  while read -r k v rest; do
    case "$k" in PPid:) pp=$v ;; State:) st=$v ;; esac
  done 2>/dev/null < "/proc/$1/status"
}
skip=" $$ "
p=$$
while [ "$p" -gt 1 ] 2>/dev/null; do
  info "$p"
  [ -n "$pp" ] || break
  skip="$skip$pp "
  p=$pp
done
scan() {
  all=; zombies=; pids=
  for d in /proc/[0-9]*; do
    p=${d#/proc/}
    case "$skip" in *" $p "*) continue ;; esac
    info "$p"
    [ -n "$pp" ] || continue
    all="$all $p:$pp"
    if [ "$st" = Z ]; then zombies="$zombies $p"; continue; fi
    if tr '\000' ' ' < "$d/cmdline" 2>/dev/null | grep -qF -- "$op"; then pids="$pids $p"; fi
  done
  found=1
  while [ -n "$found" ]; do
    found=
    for e in $all; do
      p=${e%%:*}
      case "$pids " in *" $p "*) continue ;; esac
      case "$pids " in *" ${e#*:} "*) pids="$pids $p"; found=1 ;; esac
    done
  done
}
roots=
for round in __ROUNDS__; do
  scan
  [ -n "$pids" ] || exit 0
  sig=TERM
  [ "$round" -le __TERM_ROUNDS__ ] || sig=KILL
  previous=$roots; roots=; targets=
  for e in $all; do
    p=${e%%:*}; pp=${e#*:}
    case "$pids " in *" $p "*) ;; *) continue ;; esac
    case "$zombies " in *" $p "*) continue ;; esac
    case "$all " in *":$p "*) continue ;; esac
    [ "$pp" != 1 ] || continue
    case "$pids " in
      *" $pp "*) targets="$targets $p" ;;
      *) roots="$roots $p"; case "$previous " in *" $p "*) targets="$targets $p" ;; esac ;;
    esac
  done
  if [ -n "$targets" ]; then
    echo "Stopping the database import processes ($sig):$targets"
    kill -$sig $targets 2>/dev/null
  fi
  sleep 1
done
echo "Some database import processes still run:$pids" >&2
exit 0
