f='/tmp/restore'
out='/tmp/restore.prepared'
case "$(head -c 6 "$f" | od -An -tx1 | tr -d ' \n')" in
  425a68*) bunzip2 -c "$f" > "$out" || { echo 'The bz2 backup cannot be decompressed.' >&2; exit 1; } ;;
  fd377a585a00) unxz -c "$f" > "$out" || { echo 'The xz backup cannot be decompressed.' >&2; exit 1; } ;;
  504b0304*)
    d=$(mktemp -d) && unzip -q "$f" -d "$d" || { echo 'The zip backup cannot be extracted.' >&2; exit 1; }
    [ "$(find "$d" -type f | wc -l | tr -d ' ')" = 1 ] || { echo 'A zip backup must contain exactly one file.' >&2; exit 1; }
    mv "$(find "$d" -type f)" "$out" ;;
  *) mv "$f" "$out" ;;
esac