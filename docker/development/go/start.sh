#!/bin/sh
# Runs a development instance in Go: Go answers all requests and runs all jobs, as in the image without PHP.
# PHP only creates and seeds the development database, and "php artisan" stays available for the development commands.
# A change in backend/ builds the programs again. Only the programs that changed start again.
set -eu
export PATH="/usr/local/go/bin:/command:$PATH"
cd /var/www/html

work=/tmp/coolify-go
stamp=$work/stamp
mkdir -p "$work" /run/nginx
chown www-data:www-data /run/nginx
cp docker/production/go/nginx.conf /etc/nginx/nginx.conf

changed() {
    [ -n "$(find backend ! -name '*_test.go' -newer "$stamp" -print -quit)" ]
}

build() {
    touch "$stamp"
    echo '   INFO  Building backend/ ...'
    (cd backend && nice -n 10 go build -trimpath -buildvcs=false -o "$work/" . ./cmd/web ./cmd/worker ./cmd/coolify) || {
        echo '   ERROR  The build failed. The next change starts it again.'
        return 1
    }
}

# install <built program> <installed program>: false when nothing changed.
install() {
    cmp -s "$work/$1" "/usr/local/bin/$2" && return 1
    cp "$work/$1" "/usr/local/bin/$2.new"
    mv "/usr/local/bin/$2.new" "/usr/local/bin/$2"
    echo "   INFO  New $2."
}

# restart <signal> <command line>: "coolify start" starts each program again that ends.
restart() {
    pkill "-$1" -f "^/usr/local/bin/$2" || true
}

deploy() {
    if install app coolify-go; then restart TERM 'coolify-go --port'; fi
    if install web coolify-go-web; then restart TERM 'coolify-go-web'; fi
    if install coolify coolify; then restart TERM 'coolify (realtime|terminal)'; fi
    # With USR1 the running jobs, for example a deployment, end first.
    if install worker coolify-go-worker; then restart USR1 'coolify-go-worker$'; fi
}

watch() {
    while sleep 1; do
        if changed && build; then deploy; fi
    done
}

sh /etc/s6-overlay/scripts/init-setup.sh
until build; do
    until changed; do sleep 1; done
done
for program in app:coolify-go web:coolify-go-web worker:coolify-go-worker coolify:coolify; do
    install "${program%%:*}" "${program#*:}" || true
done
watch &
export HOME=/home/www-data
exec s6-setuidgid www-data coolify start --services
