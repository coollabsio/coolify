package workload

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/models"
)

// addresses of a workload network: .1 is the gateway and .255 the broadcast.
const firstAddress, lastAddress = 2, 254

// ensureAddress gives the placement an address for the slot. The caller holds the lock of the Node, so two placements cannot get the
// same one. assigned is false when it had one.
func ensureAddress(u *apiwrite.Unit, node *models.Node, p *placement, slot string) (assigned bool, err error) {
	if p.address(slot) != "" {
		return false, nil
	}
	network, err := netip.ParsePrefix(text(node.WorkloadCIDR))
	if err != nil || !network.Addr().Is4() {
		return false, refuse("Server %s has no workload network.", node.Name)
	}
	all, err := placements(u.Ctx, "node_id=$1", node.ID)
	if err != nil {
		return false, err
	}
	used := map[string]bool{}
	for _, other := range all {
		used[text(other.MainIP)], used[text(other.NextIP)] = true, true
	}
	address := network.Masked().Addr()
	for offset := 1; offset <= lastAddress; offset++ {
		if address = address.Next(); offset < firstAddress || used[address.String()] {
			continue
		}
		found := address.String()
		column := "container_ip"
		if slot == nextSlot {
			column, p.NextIP = "next_container_ip", &found
		} else {
			p.MainIP = &found
		}
		_, err := u.Tx.ExecContext(u.Ctx, "UPDATE node_workload_nodes SET "+column+"=$1, updated_at=$2 WHERE node_workload_id=$3 AND node_id=$4 AND instance=$5",
			found, u.Now(), p.Workload, p.Node, p.Instance)
		return err == nil, err
	}
	return false, refuse("No workload address is available on this server.")
}

// ensureDNSName gives the workload its name in the network of the cluster. The caller holds the lock of the cluster.
func ensureDNSName(ctx context.Context, cluster int64, workload *models.NodeWorkload) (assigned bool, err error) {
	if text(workload.InternalDNSName) != "" {
		return false, nil
	}
	used, err := models.Pluck[models.NodeWorkload, string](ctx, "internal_dns_name", "id", "internal_dns_name IS NOT NULL AND "+
		"id IN (SELECT p.node_workload_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1)", cluster)
	if err != nil {
		return false, err
	}
	base := php.Slug(workload.Name)
	if base == "" {
		base = strings.ToLower(workload.UUID)
	}
	name := cutLabel(base, 63)
	for length := 8; slices.Contains(used, name); length += 4 {
		if length > len(workload.UUID) {
			return false, fmt.Errorf("no internal DNS name is free for workload %d", workload.ID)
		}
		suffix := "-" + strings.ToLower(workload.UUID[:length])
		name = cutLabel(base, 63-len(suffix)) + suffix
	}
	return true, models.UpdateQuietly(ctx, workload, apiwrite.M("internal_dns_name", name))
}

func cutLabel(name string, length int) string {
	return strings.TrimRight(name[:min(len(name), length)], "-")
}
