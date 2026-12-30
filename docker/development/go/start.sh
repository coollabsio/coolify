#!/bin/sh
# Runs a development instance in Go: Go answers all requests and runs all jobs, as in the image without PHP.
# PHP only creates and seeds the development database (Go creates a SQLite database), and "php artisan" stays available for the development commands.
# A change in backend/ builds the program again and restarts the server and the worker.
set -eu
export PATH="/usr/local/go/bin:/command:$PATH"
cd /var/www/html

work=/tmp/coolify-go
stamp=$work/stamp
mkdir -p "$work" /run/nginx
chown www-data:www-data /run/nginx
install -d -o www-data -g www-data -m 700 /run/coolify
cp docker/production/go/nginx.conf /etc/nginx/nginx.conf

changed() {
    [ -n "$(find backend ! -name '*_test.go' -newer "$stamp" -print -quit)" ]
}

build() {
    touch "$stamp"
    echo '   INFO  Building backend/ ...'
    (cd backend && nice -n 10 go build -trimpath -buildvcs=false -o "$work/" ./cmd/coolify) || {
        echo '   ERROR  The build failed. The next change starts it again.'
        return 1
    }
}

# install returns false when the program did not change.
install() {
    cmp -s "$work/coolify" /usr/local/bin/coolify && return 1
    cp "$work/coolify" /usr/local/bin/coolify.new
    mv /usr/local/bin/coolify.new /usr/local/bin/coolify
    echo '   INFO  New program.'
}

# "coolify start" starts both again. With USR1 the running jobs, for example a deployment, end first.
deploy() {
    install || return 0
    pkill -TERM -fx '/usr/local/bin/coolify server' || true
    pkill -USR1 -f '^/usr/local/bin/coolify worker( -schedule)?$' || true
}

watch() {
    while sleep 1; do
        if changed && build; then deploy; fi
    done
}

until build; do
    until changed; do sleep 1; done
done
install || true
sh /etc/s6-overlay/scripts/init-setup.sh
watch &
export HOME=/home/www-data
exec s6-setuidgid www-data coolify start --services
