package nodenetwork

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/remote"
	"app/models"
)

var interfaceName = regexp.MustCompile(`\A[a-zA-Z0-9_.-]{1,15}\z`)

// Repair restores the last good network state on every member Node that applied the network once. A failing Node does
// not stop the others; the failures are reported together at the end.
func Repair(ctx context.Context, s *apiwrite.Service, cluster *models.NodeCluster) error {
	script, err := repairScript(cluster.WireGuardInterface)
	if err != nil {
		return err
	}
	command := "printf %s " + remote.Quote(base64.StdEncoding.EncodeToString([]byte(script))) + " | base64 -d | bash"
	var members []*models.Node
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		members, err = models.ListOwned[models.Node](u.Ctx, cluster.TeamID, "id", "node_cluster_id=$2 AND network_applied_revision IS NOT NULL", cluster.ID)
		return err
	}); err != nil {
		return err
	}
	return clusternode.WithLock(ctx, s, fmt.Sprintf("node-cluster-network:%d", cluster.ID), 20*time.Minute, 0, func(ctx context.Context) error {
		var failures []string
		for _, node := range members {
			if _, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{command}, remote.Opts{Timeout: 300 * time.Second, DisableMultiplexing: true}); err != nil {
				failures = append(failures, node.Name+": "+clusternode.Limit(err.Error(), 500))
			}
		}
		if len(failures) > 0 {
			return &RepairError{failures}
		}
		return nil
	})
}

// RepairError has the reason of each server that was not restored. It is for the user.
type RepairError struct{ Failures []string }

func (e *RepairError) Error() string {
	return "The network could not be restored on: " + strings.Join(e.Failures, "; ")
}

func repairScript(network string) (string, error) {
	if !interfaceName.MatchString(network) {
		return "", &RepairError{[]string{"The WireGuard interface is invalid."}}
	}
	script := `set -euo pipefail
umask 077

interface='{interface}'
wireguard_config='/etc/wireguard/{interface}.conf'
wireguard_last_good='/var/lib/coolify/network/{interface}.last-good.conf'
firewall_last_good='/var/lib/coolify/network/firewall.last-good.nft'
firewall_transaction="$(mktemp /tmp/coolify-firewall-repair.XXXXXX)"
trap 'rm -f "$firewall_transaction"' EXIT

systemctl stop "coolify-network-rollback-$interface.timer" 2>/dev/null || true
systemctl stop coolify-firewall-rollback.timer 2>/dev/null || true

test -s "$wireguard_last_good"
install -m 0600 "$wireguard_last_good" "$wireguard_config"
wg-quick strip "$wireguard_config" >/dev/null
wg-quick down "$interface" >/dev/null 2>&1 || true
wg-quick up "$interface"
wg show "$interface"
wireguard_address="$(ip -4 -o address show dev "$interface" scope global | awk '{ split($4, address, "/"); print address[1]; exit }')"
test -n "$wireguard_address"
resolvectl dns "$interface" "$wireguard_address"
reverse_domains="$(
    {
        printf '%s\n' "$wireguard_address"
        wg show "$interface" allowed-ips | awk '{ for (field = 2; field <= NF; field++) print $field }'
    } | awk -F'[./]' 'NF >= 4 { print "~" $4 "." $3 "." $2 "." $1 ".in-addr.arpa" }' | sort -u | tr '\n' ' '
)"
test -n "$reverse_domains"
resolvectl domain "$interface" ~coolify.internal $reverse_domains

test -s "$firewall_last_good"
if nft list table inet coolify_cluster >/dev/null 2>&1; then
    printf '%s\n' 'delete table inet coolify_cluster' > "$firewall_transaction"
fi
cat "$firewall_last_good" >> "$firewall_transaction"
nft --check --file "$firewall_transaction"
nft --file "$firewall_transaction"

if systemctl list-unit-files corrosion.service >/dev/null 2>&1; then
    systemctl restart corrosion.service
fi
if systemctl list-unit-files coolify-discovery-dns.service >/dev/null 2>&1; then
    systemctl restart coolify-discovery-dns.service
    systemctl is-active --quiet coolify-discovery-dns.service
fi
systemctl restart sentinel.service
systemctl is-active --quiet sentinel.service`
	return strings.ReplaceAll(script, "{interface}", network), nil
}
