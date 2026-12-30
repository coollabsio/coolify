set -eu
umask 077

image=@@image@@
temporary_binary="$(mktemp /tmp/coolify-sentinel.XXXXXX)"
install -d -m 0700 /etc/coolify /app/db
backup_directory="$(mktemp -d /etc/coolify/.sentinel-install.XXXXXX)"
container_id=''
runtime="$(command -v docker || command -v podman || true)"
completed=false
changed=false
was_active=false
was_enabled=false
discovery_dns_was_active=false
had_binary=false
had_environment=false
had_unit=false
had_ca=false
had_ca_version=false

# A Node prepared before decision 0037 has no conntrack. Sentinel works without it, so a failed install does not stop the upgrade.
if ! command -v conntrack >/dev/null 2>&1; then
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq conntrack >/dev/null 2>&1 || true
fi

if systemctl is-active --quiet sentinel.service >/dev/null 2>&1; then was_active=true; fi
if systemctl is-enabled --quiet sentinel.service >/dev/null 2>&1; then was_enabled=true; fi
if systemctl is-active --quiet coolify-discovery-dns.service >/dev/null 2>&1; then discovery_dns_was_active=true; fi

cleanup() {
    if [ -n "$container_id" ]; then
        "$runtime" container rm -f "$container_id" >/dev/null 2>&1 || true
    fi
    rm -f "$temporary_binary"
    rm -f /usr/local/bin/sentinel.new /usr/local/bin/sentinel.previous.new /etc/coolify/sentinel.env.new /etc/systemd/system/sentinel.service.new /etc/coolify/sentinel.env.previous.new /etc/systemd/system/sentinel.service.previous.new
    rm -f /etc/coolify/sentinel-flux-ca.pem.new /etc/coolify/sentinel-flux-ca.version.new
    rm -rf "$backup_directory"
}

restore_file() {
    if [ "$2" = true ]; then
        mv -f "$3" "$1" || true
    else
        rm -f "$1"
    fi
}

rollback() {
    exit_code=$?
    trap - EXIT
    if [ "$changed" = true ] && [ "$completed" != true ]; then
        systemctl stop sentinel.service || true
        if [ "$was_enabled" != true ]; then
            systemctl disable sentinel.service || true
        fi
        restore_file /usr/local/bin/sentinel "$had_binary" "$backup_directory/sentinel"
        restore_file /etc/coolify/sentinel.env "$had_environment" "$backup_directory/sentinel.env"
        restore_file /etc/systemd/system/sentinel.service "$had_unit" "$backup_directory/sentinel.service"
        restore_file /etc/coolify/sentinel-flux-ca.pem "$had_ca" "$backup_directory/sentinel-flux-ca.pem"
        restore_file /etc/coolify/sentinel-flux-ca.version "$had_ca_version" "$backup_directory/sentinel-flux-ca.version"
        systemctl daemon-reload || true
        if [ "$was_enabled" = true ]; then
            systemctl enable sentinel.service || true
        fi
        if [ "$was_active" = true ]; then
            systemctl start sentinel.service || true
        fi
        if [ "$discovery_dns_was_active" = true ]; then
            systemctl restart coolify-discovery-dns.service || true
        fi
    fi
    cleanup
    exit "$exit_code"
}
trap rollback EXIT

test -n "$runtime"
"$runtime" pull "$image"
container_id="$("$runtime" create "$image" /sentinel)"
"$runtime" cp "$container_id:/sentinel" "$temporary_binary"
test -s "$temporary_binary"

install -m 0755 "$temporary_binary" /usr/local/bin/sentinel.new
printf '%s' '@@environment@@' | base64 -d > /etc/coolify/sentinel.env.new
chmod 0600 /etc/coolify/sentinel.env.new
printf '%s' '@@unit@@' | base64 -d > /etc/systemd/system/sentinel.service.new
chmod 0644 /etc/systemd/system/sentinel.service.new
printf %s @@certificate@@ | base64 -d > /etc/coolify/sentinel-flux-ca.pem.new
chmod 0644 /etc/coolify/sentinel-flux-ca.pem.new
openssl x509 -in /etc/coolify/sentinel-flux-ca.pem.new -noout
printf %s @@version@@ | base64 -d > /etc/coolify/sentinel-flux-ca.version.new
chmod 0644 /etc/coolify/sentinel-flux-ca.version.new
grep -Eq '^[1-9][0-9]*$' /etc/coolify/sentinel-flux-ca.version.new

if [ -e /usr/local/bin/sentinel ]; then cp -a /usr/local/bin/sentinel "$backup_directory/sentinel"; had_binary=true; fi
if [ -e /etc/coolify/sentinel.env ]; then cp -a /etc/coolify/sentinel.env "$backup_directory/sentinel.env"; had_environment=true; fi
if [ -e /etc/systemd/system/sentinel.service ]; then cp -a /etc/systemd/system/sentinel.service "$backup_directory/sentinel.service"; had_unit=true; fi
if [ -e /etc/coolify/sentinel-flux-ca.pem ]; then cp -a /etc/coolify/sentinel-flux-ca.pem "$backup_directory/sentinel-flux-ca.pem"; had_ca=true; fi
if [ -e /etc/coolify/sentinel-flux-ca.version ]; then cp -a /etc/coolify/sentinel-flux-ca.version "$backup_directory/sentinel-flux-ca.version"; had_ca_version=true; fi

changed=true
mv -f /etc/coolify/sentinel-flux-ca.pem.new /etc/coolify/sentinel-flux-ca.pem
mv -f /etc/coolify/sentinel-flux-ca.version.new /etc/coolify/sentinel-flux-ca.version
mv -f /usr/local/bin/sentinel.new /usr/local/bin/sentinel
mv -f /etc/coolify/sentinel.env.new /etc/coolify/sentinel.env
mv -f /etc/systemd/system/sentinel.service.new /etc/systemd/system/sentinel.service

systemctl daemon-reload
systemctl enable sentinel.service
systemctl restart sentinel.service
systemctl is-active --quiet sentinel.service
if [ "$discovery_dns_was_active" = true ]; then
    systemctl restart coolify-discovery-dns.service
    systemctl is-active --quiet coolify-discovery-dns.service
fi

attempt=0
until curl --fail --silent --connect-timeout 2 --max-time 5 http://127.0.0.1:8888/api/health >/dev/null; do
    attempt=$((attempt + 1))
    if [ "$attempt" -ge 30 ]; then
        journalctl --unit sentinel.service --no-pager --lines 50
        exit 1
    fi
    sleep 1
done

if [ "$had_binary" = true ]; then
    install -m 0755 "$backup_directory/sentinel" /usr/local/bin/sentinel.previous.new
    mv -f /usr/local/bin/sentinel.previous.new /usr/local/bin/sentinel.previous
fi
if [ "$had_environment" = true ]; then
    install -m 0600 "$backup_directory/sentinel.env" /etc/coolify/sentinel.env.previous.new
    mv -f /etc/coolify/sentinel.env.previous.new /etc/coolify/sentinel.env.previous
else
    rm -f /etc/coolify/sentinel.env.previous
fi
if [ "$had_unit" = true ]; then
    install -m 0644 "$backup_directory/sentinel.service" /etc/systemd/system/sentinel.service.previous.new
    mv -f /etc/systemd/system/sentinel.service.previous.new /etc/systemd/system/sentinel.service.previous
else
    rm -f /etc/systemd/system/sentinel.service.previous
fi

completed=true
trap - EXIT
cleanup