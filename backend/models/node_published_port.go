package models

import "time"

// NodePublishedPort is a row of node_published_ports.
type NodePublishedPort struct {
	ID             int64      `db:"id" json:"id"`
	UUID           string     `db:"uuid" json:"uuid"`
	NodeClusterID  int64      `db:"node_cluster_id" json:"node_cluster_id"`
	NodeWorkloadID int64      `db:"node_workload_id" json:"node_workload_id"`
	Protocol       string     `db:"protocol" json:"protocol"`
	HostPort       int64      `db:"host_port" json:"host_port"`
	ContainerPort  int64      `db:"container_port" json:"container_port"`
	SourceCidrs    *JSON      `db:"source_cidrs" json:"source_cidrs"`
	CreatedAt      *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt      *time.Time `db:"updated_at" json:"updated_at"`
}

func (NodePublishedPort) TableName() string  { return "node_published_ports" }
func (NodePublishedPort) RecordKind() string { return "node_published_port" }
