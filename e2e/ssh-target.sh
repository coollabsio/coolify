#!/usr/bin/env bash
# Starts an SSH target for the server journeys of the UI tests (e2e/ui/servers.spec.ts):
# a Docker-in-Docker container with sshd, on the Docker network of the Coolify instance.
# It has its own Docker daemon, so its proxy and Sentinel do not touch the servers that the instance has.
#
#   e2e/ssh-target.sh start <docker-network>   prints the SSH_TARGET_* variables for the tests
#   e2e/ssh-target.sh stop
#
# Network: `coolify` for an install with scripts/install.sh, or the network of the Coolify container
# of a dev instance (docker inspect <container> -f '{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}').
set -euo pipefail

name="${SSH_TARGET_CONTAINER:-coolify-e2e-ssh-target}"
image="docker:29-dind"
key_file="$(cd "$(dirname "$0")" && pwd)/.auth/ssh-target-key"

case "${1:-}" in
start)
    network="${2:?usage: $0 start <docker-network>}"
    docker rm -f "$name" >/dev/null 2>&1 || true
    mkdir -p "$(dirname "$key_file")"
    rm -f "$key_file" "$key_file.pub"
    ssh-keygen -q -t ed25519 -N '' -C e2e-ssh-target -f "$key_file"

    docker run -d --privileged --name "$name" --hostname "$name" --network "$network" "$image" >/dev/null
    docker exec -i "$name" sh -euc '
        apk add --no-cache openssh-server >/dev/null
        ssh-keygen -A >/dev/null
        mkdir -p -m 700 /root/.ssh
        cat > /root/.ssh/authorized_keys
        chmod 600 /root/.ssh/authorized_keys
        /usr/sbin/sshd -o PermitRootLogin=prohibit-password -o PasswordAuthentication=no
    ' < "$key_file.pub"
    for _ in $(seq 1 60); do
        if docker exec "$name" docker info >/dev/null 2>&1; then
            break
        fi
        sleep 1
    done
    docker exec "$name" docker info >/dev/null

    echo "SSH_TARGET_HOST=$name"
    echo "SSH_TARGET_PORT=22"
    echo "SSH_TARGET_USER=root"
    echo "SSH_TARGET_KEY_FILE=$key_file"
    ;;
stop)
    docker rm -f "$name" >/dev/null 2>&1 || true
    ;;
*)
    echo "usage: $0 start <docker-network> | stop" >&2
    exit 1
    ;;
esac
