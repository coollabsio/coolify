set -eu
command -v systemctl >/dev/null
package_manager=''
for candidate in apt-get dnf yum; do
    if command -v "$candidate" >/dev/null; then package_manager="$candidate"; break; fi
done
test -n "$package_manager"
printf 'hostname=%s\n' "$(hostname)"
printf 'os=%s\n' "$(. /etc/os-release && printf '%s %s' "$NAME" "$VERSION_ID")"
printf 'arch=%s\n' "$(uname -m)"
printf 'cpus=%s\n' "$(getconf _NPROCESSORS_ONLN)"
printf 'memory_bytes=%s\n' "$(awk '/MemTotal/ { print $2 * 1024 }' /proc/meminfo | cut -d. -f1)"
printf 'package_manager=%s\n' "$package_manager"
printf 'podman_version=%s\n' "$(cat /etc/coolify/podman-version 2>/dev/null || echo none)"
# A Docker Engine socket is a real socket. On a Node, /run/docker.sock is a link to the Podman socket.
if [ -S /var/run/docker.sock ] && [ ! -L /var/run/docker.sock ] && [ ! -L /run/docker.sock ]; then echo docker_engine=yes; else echo docker_engine=no; fi
if [ -d /data/coolify/proxy ] || [ -d /data/coolify/applications ]; then echo coolify_v4=yes; else echo coolify_v4=no; fi