package nodenetwork

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// PublishedPort is a host port that every Node of a cluster forwards to a workload (decisions 0016 and 0037).
type PublishedPort struct {
	Workload, Node int64  // The first placement. A port forwards to one container.
	Mesh           string // The WireGuard address of the Node.
	Protocol       string
	Host           int64
	Container      int64
	Sources        []string // IPv4 CIDRs. Empty allows every address.
}

// PublishedPorts are the ports of the cluster whose workload is placed on one of its Nodes.
func PublishedPorts(ctx context.Context, cluster int64) ([]PublishedPort, error) {
	type row struct {
		Workload  int64        `db:"node_workload_id"`
		Node      int64        `db:"node_id"`
		Mesh      *string      `db:"wireguard_ip"`
		Protocol  string       `db:"protocol"`
		Host      int64        `db:"host_port"`
		Container int64        `db:"container_port"`
		Sources   *models.JSON `db:"source_cidrs"`
	}
	rows, err := models.Select[row](ctx, `SELECT o.node_workload_id, p.node_id, n.wireguard_ip, o.protocol, o.host_port, o.container_port, o.source_cidrs
FROM node_published_ports o
JOIN node_workload_nodes p ON p.node_workload_id=o.node_workload_id AND p.instance=1
JOIN nodes n ON n.id=p.node_id AND n.node_cluster_id=o.node_cluster_id
WHERE o.node_cluster_id=$1 ORDER BY o.protocol, o.host_port, p.node_id`, cluster)
	if err != nil {
		return nil, err
	}
	var ports []PublishedPort
	for _, row := range rows {
		if last := len(ports) - 1; last >= 0 && ports[last].Protocol == row.Protocol && ports[last].Host == row.Host {
			continue
		}
		port := PublishedPort{Workload: row.Workload, Node: row.Node, Protocol: row.Protocol, Host: row.Host, Container: row.Container, Sources: []string{}}
		if row.Mesh != nil {
			port.Mesh = *row.Mesh
		}
		list, _ := row.Sources.Decode().([]any)
		for _, source := range list {
			port.Sources = append(port.Sources, apiwrite.String(source))
		}
		ports = append(ports, port)
	}
	return ports, nil
}

// published are the ports that this Node forwards to another one. The Node of the workload gets no rule here: its Sentinel opens the
// port for the container that runs (see workload.changeSet), so a deployment, a stop or a start needs no new network revision.
func (p *plan) published(node *models.Node) (rules []*controlv1.FirewallPublishedPort) {
	for _, port := range p.ports {
		if port.Node == node.ID || port.Mesh == "" {
			continue
		}
		rules = append(rules, &controlv1.FirewallPublishedPort{
			Protocol: port.Protocol, HostPort: uint32(port.Host), DestinationIp: port.Mesh, ContainerPort: uint32(port.Host), SourceCidrs: port.Sources,
		})
	}
	return rules
}

// supportsPorts refuses a Node that would leave the ports closed without a notice.
func (p *plan) supportsPorts(node *models.Node) error {
	if len(p.ports) == 0 {
		return nil
	}
	for _, capability := range []string{protocol.CapabilityFirewallPublishedPorts, protocol.CapabilityPublishedPortsLocal} {
		if supported, known := clusternode.Supports(node, capability); known && !supported {
			return errors.New("This server does not support published ports. Upgrade Sentinel and try again.")
		}
	}
	return nil
}

// clusterRules are the firewall rules that users add between applications, or from a Node to an application. A rule of an application
// also covers its previews, except the ones of a pull request from a fork (decision 0025). Both containers of a placement are in the
// rules, so a deployment needs no new network revision.
func clusterRules(ctx context.Context, cluster int64) ([]*controlv1.FirewallRule, error) {
	type row struct {
		Source      string `db:"source"`
		Destination string `db:"destination"`
		Protocol    string `db:"protocol"`
		Port        int64  `db:"port"`
	}
	rows, err := models.Select[row](ctx, `WITH addresses AS (
    SELECT p.node_workload_id, p.container_ip AS ip FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1
    UNION SELECT p.node_workload_id, p.next_container_ip FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1
), sources AS (
    SELECT r.id, n.wireguard_ip AS ip FROM node_firewall_rules r JOIN nodes n ON n.id=r.source_node_id AND n.node_cluster_id=r.node_cluster_id
    UNION SELECT r.id, a.ip FROM node_firewall_rules r JOIN addresses a ON a.node_workload_id=r.source_workload_id
    UNION SELECT r.id, a.ip FROM node_firewall_rules r JOIN node_workloads w ON w.preview_of_id=r.source_workload_id AND NOT w.pull_request_from_fork
        JOIN addresses a ON a.node_workload_id=w.id
)
SELECT DISTINCT s.ip AS source, d.ip AS destination, r.protocol, r.port FROM node_firewall_rules r
JOIN sources s ON s.id=r.id JOIN addresses d ON d.node_workload_id=r.destination_workload_id
WHERE r.node_cluster_id=$1 AND COALESCE(s.ip, '')<>'' AND COALESCE(d.ip, '')<>'' AND s.ip<>d.ip
ORDER BY source, destination, protocol, port`, cluster)
	if err != nil {
		return nil, err
	}
	rules := make([]*controlv1.FirewallRule, len(rows))
	for i, row := range rows {
		rules[i] = &controlv1.FirewallRule{SourceIp: row.Source, DestinationIp: row.Destination, Protocol: row.Protocol, Port: uint32(row.Port)}
	}
	return rules, nil
}
