package nodenetwork

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"

	"app/internal/clusternode"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// ReservedNamespaces are the names under coolify.internal that no stack can have.
var ReservedNamespaces = []string{"default", "nodes", "cluster"}

var underscoreLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9_-]{0,61}[a-zA-Z0-9])?$`)

// ValidServiceName tells whether the service of a stack can have an internal DNS name. Older Sentinels refuse a name with "_".
func ValidServiceName(name string, underscore bool) bool {
	return label.MatchString(name) || underscore && underscoreLabel.MatchString(name)
}

// SupportsUnderscoreNames tells whether every usable Node accepts a name with "_". One that does not refuses the whole list.
func SupportsUnderscoreNames(members []*models.Node) bool {
	return Supported(members, protocol.CapabilityDiscoveryNamesUnderscore)
}

// Supported tells whether the cluster has a usable Node, and each one reports the capability.
func Supported(members []*models.Node, capability string) bool {
	usable := false
	for _, node := range members {
		if !node.IsUsable {
			continue
		}
		if usable = true; !reports(node, capability) {
			return false
		}
	}
	return usable
}

func reports(node *models.Node, capability string) bool {
	supported, _ := clusternode.Supports(node, capability)
	return supported
}

// stackNames are the names <service>.<stack>.coolify.internal.
func stackNames(ctx context.Context, cluster int64, underscore bool) ([]*controlv1.WorkloadName, error) {
	type row struct {
		UUID      string `db:"uuid"`
		Service   string `db:"stack_service"`
		Namespace string `db:"dns_label"`
	}
	rows, err := models.Select[row](ctx, `SELECT w.uuid, w.stack_service, s.dns_label FROM node_workloads w JOIN node_stacks s ON s.id=w.node_stack_id
WHERE s.node_cluster_id=$1 AND w.stack_service IS NOT NULL AND w.id IN (SELECT p.node_workload_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1)
ORDER BY w.id`, cluster)
	var list []*controlv1.WorkloadName
	seen := map[[2]string]bool{}
	for _, row := range rows {
		name := strings.ToLower(row.Service)
		if key := [2]string{row.Namespace, name}; !seen[key] && label.MatchString(row.Namespace) && !slices.Contains(ReservedNamespaces, row.Namespace) &&
			ValidServiceName(name, underscore) {
			seen[key] = true
			list = append(list, &controlv1.WorkloadName{Name: name, WorkloadId: row.UUID, Namespace: row.Namespace})
		}
	}
	return list, err
}

// stackRules allow all traffic between the services of a stack, as the network of a Compose project does.
func stackRules(ctx context.Context, cluster int64) ([]*controlv1.FirewallStackRule, error) {
	type row struct {
		Stack    int64   `db:"node_stack_id"`
		Workload int64   `db:"id"`
		Main     *string `db:"container_ip"`
		Next     *string `db:"next_container_ip"`
	}
	rows, err := models.Select[row](ctx, `SELECT w.node_stack_id, w.id, p.container_ip, p.next_container_ip FROM node_workload_nodes p
JOIN nodes n ON n.id=p.node_id JOIN node_workloads w ON w.id=p.node_workload_id JOIN node_stacks s ON s.id=w.node_stack_id
WHERE n.node_cluster_id=$1 AND s.node_cluster_id=$1`, cluster)
	type address struct {
		workload int64
		ip       string
	}
	stacks := map[int64][]address{}
	for _, row := range rows {
		for _, ip := range []*string{row.Main, row.Next} {
			if filled(ip) {
				stacks[row.Stack] = append(stacks[row.Stack], address{row.Workload, *ip})
			}
		}
	}
	var rules []*controlv1.FirewallStackRule
	for _, addresses := range stacks {
		for _, source := range addresses {
			for _, destination := range addresses {
				if source.workload != destination.workload {
					rules = append(rules, &controlv1.FirewallStackRule{SourceIp: source.ip, DestinationIp: destination.ip})
				}
			}
		}
	}
	slices.SortFunc(rules, func(a, b *controlv1.FirewallStackRule) int {
		return cmp.Or(cmp.Compare(a.SourceIp, b.SourceIp), cmp.Compare(a.DestinationIp, b.DestinationIp))
	})
	return rules, err
}
