package models

import "time"

// NodeFirewallRule is a row of node_firewall_rules.
type NodeFirewallRule struct {
	ID                    int64      `db:"id" json:"id"`
	UUID                  string     `db:"uuid" json:"uuid"`
	NodeClusterID         int64      `db:"node_cluster_id" json:"node_cluster_id"`
	SourceWorkloadID      *int64     `db:"source_workload_id" json:"source_workload_id"`
	DestinationWorkloadID int64      `db:"destination_workload_id" json:"destination_workload_id"`
	Protocol              string     `db:"protocol" json:"protocol"`
	Port                  int64      `db:"port" json:"port"`
	SourceNodeID          *int64     `db:"source_node_id" json:"source_node_id"`
	CreatedAt             *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt             *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodeFirewallRule) TableName() string  { return "node_firewall_rules" }
func (NodeFirewallRule) RecordKind() string { return "node_firewall_rule" }
