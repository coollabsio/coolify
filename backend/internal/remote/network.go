package remote

import (
	"context"
	"os"
	"path/filepath"
	"regexp"

	"app/internal/phpvalue"
)

// NetworkEnsureCommand is dockerProxyNetworkEnsureCommand(): it creates the network of a destination if it does
// not exist, with IPv6 where Docker can do it.
func NetworkEnsureCommand(network string) string {
	return "sh -c " + Quote("net="+Quote(network)+"\n"+`docker network inspect "$net" >/dev/null 2>&1 && exit 0
if docker network create --attachable --ipv6 "$net" >/dev/null 2>&1; then
    case "$(docker network inspect --format '{{range .IPAM.Config}}{{.Gateway}} {{end}}' "$net" 2>/dev/null)" in
        */*) docker network rm "$net" >/dev/null 2>&1 && docker network create --attachable "$net" >/dev/null ;;
    esac
else
    docker network create --attachable "$net" >/dev/null
fi
exit 0`)
}

// NetworkConnectCommand is dockerProxyNetworkConnectCommand(): it connects coolify-proxy to the network without
// making it the default gateway of the proxy.
func NetworkConnectCommand(network string) string {
	safe := Quote(network)
	return "docker network connect --gw-priority -1 " + safe + " coolify-proxy >/dev/null 2>&1 || docker network connect " + safe + " coolify-proxy >/dev/null 2>&1 || true"
}

var knownHostsSum = regexp.MustCompile(`_[0-9a-f]{16}$`)

// DeleteStaleKnownHosts is deleteStaleKnownHostsFiles(): it deletes the known_hosts files of old host keys of the
// server. An empty pinnedKey deletes every file of the server.
func (r *Runner) DeleteStaleKnownHosts(_ context.Context, serverUUID, pinnedKey string) {
	keep := ""
	if phpvalue.Filled(pinnedKey) {
		keep, _ = r.knownHostsFile(serverUUID, pinnedKey)
	}
	files, _ := filepath.Glob(filepath.Join(r.sshDir("known_hosts"), "known_hosts_"+serverUUID+"_*"))
	for _, file := range files {
		if file != keep && knownHostsSum.MatchString(file) {
			_ = os.Remove(file)
		}
	}
}
