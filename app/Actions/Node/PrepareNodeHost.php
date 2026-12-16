<?php

namespace App\Actions\Node;

use App\Models\Node;
use Lorisleiva\Actions\Concerns\AsAction;

class PrepareNodeHost
{
    use AsAction;

    /**
     * Every Node runs this Podman version from github.com/coollabsio/podman, not the Podman of its distribution.
     * To change it, set the version and the SHA-256 values from the SHA256SUMS file of its release.
     */
    public const PODMAN_VERSION = '6.2.1';

    /** @var array{amd64: string, arm64: string} */
    public const PODMAN_SHA256 = [
        'amd64' => '2bea25f2ed5d25a23f870e29608693eef0dacd7b8eaf347a8d04b6473a013990',
        'arm64' => 'bd42a769fd0681b567bc3424bb282f13ed9afd659842d610f3c28b75a7abf3cf',
    ];

    public function handle(Node $node): string
    {
        return instant_remote_process([InstallSentinel::hostCommand($node, self::installationScript())], $node, timeout: 900, disableMultiplexing: true);
    }

    public static function installationScript(): string
    {
        return sprintf(
            "set -eu\npodman_version=%s\npodman_amd64_sha256=%s\npodman_arm64_sha256=%s\n",
            self::PODMAN_VERSION,
            self::PODMAN_SHA256['amd64'],
            self::PODMAN_SHA256['arm64'],
        ).<<<'SH'
case "$(uname -m)" in
    x86_64) podman_arch=amd64 podman_sha256="$podman_amd64_sha256" ;;
    aarch64) podman_arch=arm64 podman_sha256="$podman_arm64_sha256" ;;
    *) echo "Podman is not available for the $(uname -m) architecture." >&2; exit 1 ;;
esac
# A Node links /run/docker.sock to Podman, which would break Docker Engine and every v4 resource on this server (decisions 0045 and 0055).
if [ -S /var/run/docker.sock ] && [ ! -L /var/run/docker.sock ] && [ ! -L /run/docker.sock ]; then
    echo 'Docker Engine runs on this server. A Node needs a server without Docker. Use a clean server, or move the resources of a v4 server with Move to cluster.' >&2
    exit 1
fi
# The first release supports only Ubuntu and Debian releases that still get security updates (decision 0040).
os_id="$(sed -n 's/^ID=//p' /etc/os-release 2>/dev/null | tr -d '"')"
os_version="$(sed -n 's/^VERSION_ID=//p' /etc/os-release 2>/dev/null | tr -d '"')"
case "$os_id" in
    ubuntu) os_minimum=22.04 ;;
    debian) os_minimum=12 ;;
    *) os_minimum= ;;
esac
# Only Ubuntu LTS releases (22.04, 24.04, 26.04): an interim release gets security updates for 9 months only.
if [ "$os_id" = ubuntu ]; then
    case "$os_version" in
        [0-9][02468].04) ;;
        *) os_minimum= ;;
    esac
fi
if [ -z "$os_minimum" ] || [ -z "$os_version" ] || [ "$(printf '%s\n%s\n' "$os_minimum" "$os_version" | sort -V | head -n 1)" != "$os_minimum" ]; then
    echo "${os_id:-This operating system} ${os_version} is not supported for a Node. Use Ubuntu 22.04 LTS or a later LTS release, or Debian 12 or later." >&2
    exit 1
fi
if [ "$(stat -fc %T /sys/fs/cgroup)" != cgroup2fs ]; then
    echo 'Podman needs cgroup v2, but this server uses cgroup v1. Add systemd.unified_cgroup_hierarchy=1 to GRUB_CMDLINE_LINUX in /etc/default/grub, run update-grub, and restart the server.' >&2
    exit 1
fi
# conntrack: Sentinel deletes the stale NAT entries of a published port when its destination changes (decision 0037).
if ! command -v wg >/dev/null || ! command -v nft >/dev/null || ! command -v iptables >/dev/null || ! command -v curl >/dev/null || ! command -v rsync >/dev/null || ! command -v zstd >/dev/null || ! command -v conntrack >/dev/null; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y wireguard-tools nftables iptables conntrack curl rsync zstd ca-certificates
fi
# A WireGuard link loads the module, or uses the WireGuard that is built into the kernel.
if ! ip link add coolify-wgtest type wireguard 2>/dev/null; then
    echo 'The kernel of this server has no WireGuard, which the cluster network needs.' >&2
    exit 1
fi
ip link delete coolify-wgtest
if [ "$(cat /etc/coolify/podman-version 2>/dev/null || true)" != "$podman_version" ]; then
    if [ -e /var/lib/containers/storage/libpod/bolt_state.db ]; then
        echo "This server has containers of an older Podman that Podman $podman_version cannot read. Remove them, or use a clean server." >&2
        exit 1
    fi
    podman_download="$(mktemp -d)"
    curl -fsSL -o "$podman_download/podman.tar.gz" "https://github.com/coollabsio/podman/releases/download/v$podman_version/podman-linux-$podman_arch.tar.gz"
    echo "$podman_sha256  $podman_download/podman.tar.gz" | sha256sum -c -
    tar -xzf "$podman_download/podman.tar.gz" -C "$podman_download"
    systemctl stop podman.socket podman.service 2>/dev/null || true
    cp -r "$podman_download/podman-linux-$podman_arch/usr" "$podman_download/podman-linux-$podman_arch/etc" /
    rm -rf "$podman_download"
    systemctl daemon-reload
    install -d -m 0700 /etc/coolify
    printf '%s\n' "$podman_version" > /etc/coolify/podman-version
fi
systemctl enable --now podman.socket
systemctl is-active --quiet podman.socket
# /run is a tmpfs, so a plain symlink is lost at each boot.
printf 'L+ /run/docker.sock - - - - /run/podman/podman.sock\n' > /etc/tmpfiles.d/coolify-docker-socket.conf
systemd-tmpfiles --create /etc/tmpfiles.d/coolify-docker-socket.conf
test -S /var/run/docker.sock
# The journal keeps at most 500 MB instead of the systemd default of 10% of the disk (decision 0027).
if ! grep -qx 'SystemMaxUse=500M' /etc/systemd/journald.conf.d/coolify.conf 2>/dev/null; then
    install -d -m 0755 /etc/systemd/journald.conf.d
    printf '[Journal]\nSystemMaxUse=500M\n' > /etc/systemd/journald.conf.d/coolify.conf
    systemctl restart systemd-journald || true
fi
podman info --format json >/dev/null
SH;
    }
}
