# shellcheck shell=bash
# The virtual machines of scripts/test-vm and scripts/upgrade-test. Source this file and set $work, the directory of one
# VM, and $ssh_port, its SSH port on the host. $address is the host address of all ports.
address=127.0.0.1

fail() { echo "$*" >&2; exit 1; }

guest() {
    ssh -F /dev/null -i "$work/key" -p "$ssh_port" -o BatchMode=yes -o IdentitiesOnly=yes \
        -o ConnectTimeout=4 -o ServerAliveInterval=10 -o ServerAliveCountMax=6 \
        -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="$work/hosts" "root@$address" "$@"
}

# After a crash of the host, the PID file stays and the PID can belong to another process.
vm_running() {
    local pid
    pid=$(cat "$work/pid" 2>/dev/null) && [[ $pid =~ ^[0-9]+$ ]] && grep -qaF "file=$work/disk.qcow2," "/proc/$pid/cmdline" 2>/dev/null
}

vm_ubuntu() {
    local file=$1 url=https://cloud-images.ubuntu.com/noble/current
    curl -fSL "$url/noble-server-cloudimg-amd64.img" -o "$file.part"
    curl -fsSL "$url/SHA256SUMS" | awk '/[ *]noble-server-cloudimg-amd64.img$/ {print $1 "  '"${file##*/}"'.part"}' | (cd "${file%/*}" && sha256sum -c -)
    mv "$file.part" "$file"
}

# vm_disk <Ubuntu image> <host name> [file with more SSH keys]
vm_disk() {
    [[ $(uname -m) == x86_64 && -r /dev/kvm && -w /dev/kvm ]] || fail 'Linux x86-64 with KVM required'
    qemu-img create -q -f qcow2 -F qcow2 -b "$(realpath "$1")" "$work/disk.qcow2" 32G
    # Old installers remove an SSH key with "coolify" in its comment.
    ssh-keygen -q -t ed25519 -N '' -C test-vm -f "$work/key"
    printf 'instance-id: %s\nlocal-hostname: %s\n' "$2" "$2" >"$work/meta-data"
    {
        printf '#cloud-config\ndisable_root: false\nssh_pwauth: false\nusers:\n  - name: root\n    ssh_authorized_keys:\n'
        { cat "$work/key.pub"; [[ -z ${3:-} ]] || grep -E '^(ssh|ecdsa|sk)-' "$3" || true; } | sed 's/^/      - /'
    } >"$work/user-data"
    xorriso -as mkisofs -quiet -V cidata -J -r -o "$work/seed.iso" "$work/user-data" "$work/meta-data"
}

# vm_boot <CPUs> <MiB> <host port:guest port>...
vm_boot() {
    local cpus=$1 memory=$2 pair forwards=''
    local -a scope=()
    shift 2
    for pair in "$@"; do forwards+=",hostfwd=tcp:$address:${pair%:*}-:${pair#*:}"; done
    # In its own scope, the VM stays when the session of the caller ends.
    if [[ $EUID == 0 && -d /run/systemd/system ]]; then scope=(systemd-run --quiet --collect --scope); fi
    "${scope[@]}" qemu-system-x86_64 -enable-kvm -cpu host -smp "$cpus" -m "$memory" -display none -daemonize \
        -pidfile "$work/pid" -serial "file:$work/console.log" -monitor "unix:$work/monitor,server=on,wait=off" \
        -drive "file=$work/disk.qcow2,if=virtio,format=qcow2,discard=unmap" -cdrom "$work/seed.iso" \
        -nic "user,model=virtio-net-pci$forwards" 9>&-
    for _ in {1..90}; do
        if guest true 2>/dev/null; then
            guest 'timeout 180 cloud-init status --wait'
            return
        fi
        sleep 2
    done
    fail "VM failed to start. See $work/console.log"
}

vm_stop() {
    vm_running || return 0
    guest 'systemctl poweroff' || true
    for _ in {1..60}; do
        vm_running || return 0
        sleep 2
    done
    fail 'VM did not shut down. Disk unchanged.'
}

# Without a shutdown of the guest, so that it also works for a VM that did not start.
vm_destroy() {
    if vm_running; then
        kill "$(cat "$work/pid")"
        for _ in {1..30}; do
            vm_running || break
            sleep 1
        done
        ! vm_running || fail 'VM did not stop'
    fi
    find "$work" -depth -delete
}

healthy() {
    for _ in {1..100}; do
        # The guest shell expands the container names. An installation with SQLite has no database and Redis containers.
        # shellcheck disable=SC2016
        if guest 'for name in coolify $(docker ps -a --format "{{.Names}}" | grep -xE "coolify-(db|redis)"); do
            test "$(docker inspect -f "{{.State.Health.Status}}" "$name" 2>/dev/null)" = healthy || exit 1
        done'; then return; fi
        sleep 3
    done
    fail 'Coolify containers did not become healthy'
}

# vm_upgrade <image tag> <helper tag> <registry> runs the published upgrade script and waits for the new container. The
# script ends before the change of the container. With a moving tag, only its status tells when the change is done.
vm_upgrade() {
    guest "bash -se -- $1 $2 $3" <<'GUEST'
cd /data/coolify/source
curl -fsSL https://cdn.coollabs.io/coolify/upgrade.sh -o upgrade.sh
bash upgrade.sh "$1" "$2" "$3"
for i in {1..120}; do
    status=$(cat .upgrade-status 2>/dev/null || true)
    if [[ $status == error* ]]; then break; fi
    if [[ -z $status || $status == 6* ]] &&
        [[ $(docker inspect -f '{{.Config.Image}} {{.State.Health.Status}}' coolify 2>/dev/null || true) == "$3/coollabsio/coolify:$1 healthy" ]]; then
        exit 0
    fi
    sleep 3
done
echo 'Upgrade failed. Check /data/coolify/source/upgrade-*.log in the guest.' >&2
exit 1
GUEST
}
