package clusteradmin

import (
	"context"
	"database/sql"

	"app/internal/apiwrite"
	"app/internal/nodenetwork"
	"app/models"
)

// AddFirewallRule is ManageNodeClusterSettings::addFirewallRule(). The source is a workload or a Node of the mesh,
// and the destination a workload. An existing rule is not added again.
func AddFirewallRule(u *apiwrite.Unit, cluster *models.NodeCluster, sourceType, sourceUUID, destinationUUID, protocol string, port int64) (*models.NodeFirewallRule, bool, error) {
	if protocol == "icmp" {
		port = 0
	}
	portRules := []any{"required", "integer"}
	if protocol == "icmp" {
		portRules = append(portRules, "in:0")
	} else {
		portRules = append(portRules, "between:1,65535")
	}
	inputs := apiwrite.Input{Map: apiwrite.M(
		"source_type", sourceType, "source", sourceUUID, "destination", destinationUUID, "protocol", protocol, "port", port,
	)}
	err := check(inputs, nil,
		apiwrite.F("source_type", "required", "in:workload,node"),
		apiwrite.F("source", "required", "string"),
		apiwrite.F("destination", "required", "string"),
		apiwrite.F("protocol", "required", "in:tcp,udp,icmp"),
		apiwrite.F("port", portRules...),
	)
	if err != nil {
		return nil, false, err
	}
	var sourceWorkload *models.NodeWorkload
	var sourceNode *models.Node
	if sourceType == "workload" {
		if sourceWorkload, err = meshWorkloadByUUID(u.Ctx, cluster, sourceUUID); err != nil {
			return nil, false, err
		}
	} else {
		if sourceNode, err = models.FirstOwned[models.Node](u.Ctx, cluster.TeamID, "", "node_cluster_id=$2 AND uuid=$3", cluster.ID, sourceUUID); err != nil {
			return nil, false, err
		}
	}
	destination, err := meshWorkloadByUUID(u.Ctx, cluster, destinationUUID)
	if err != nil {
		return nil, false, err
	}
	errs := apiwrite.NewErrors()
	if sourceWorkload == nil && sourceNode == nil {
		errs.Add("source", "Select a workload or server from this mesh.")
	}
	if destination == nil {
		errs.Add("destination", "Select a workload from this mesh.")
	} else if sourceWorkload != nil && sourceWorkload.ID == destination.ID {
		errs.Add("destination", "The source and destination must be different applications.")
	}
	if errs.Any() {
		return nil, false, invalid(errs)
	}
	var sourceWorkloadID, sourceNodeID any
	if sourceWorkload != nil {
		sourceWorkloadID = sourceWorkload.ID
	}
	if sourceNode != nil {
		sourceNodeID = sourceNode.ID
	}
	rule, err := models.First[models.NodeFirewallRule](u.Ctx, "id", `node_cluster_id=$1
 AND (source_workload_id=$2 OR (source_workload_id IS NULL AND $2 IS NULL))
 AND (source_node_id=$3 OR (source_node_id IS NULL AND $3 IS NULL))
 AND destination_workload_id=$4 AND protocol=$5 AND port=$6`, cluster.ID, sourceWorkloadID, sourceNodeID, destination.ID, protocol, port)
	if err != nil {
		return nil, false, err
	}
	created := false
	if rule == nil {
		rule, err = models.Create[models.NodeFirewallRule](u.Ctx, apiwrite.M(
			"node_cluster_id", cluster.ID, "source_workload_id", sourceWorkloadID, "source_node_id", sourceNodeID,
			"destination_workload_id", destination.ID, "protocol", protocol, "port", port,
		))
		if err != nil {
			return nil, false, err
		}
		created = true
	}
	if created {
		if _, err := nodenetwork.Queue(u, cluster.ID); err != nil {
			return nil, false, err
		}
	}
	return rule, created, nil
}

// RemoveFirewallRule is ManageNodeClusterSettings::removeFirewallRule().
func RemoveFirewallRule(u *apiwrite.Unit, cluster *models.NodeCluster, rule *models.NodeFirewallRule) error {
	if rule == nil || rule.NodeClusterID != cluster.ID {
		return sql.ErrNoRows
	}
	if err := models.Delete[models.NodeFirewallRule](u.Ctx, rule); err != nil {
		return err
	}
	_, err := nodenetwork.Queue(u, cluster.ID)
	return err
}

func meshWorkloadByUUID(ctx context.Context, cluster *models.NodeCluster, uuid string) (*models.NodeWorkload, error) {
	return models.FirstOwned[models.NodeWorkload](ctx, cluster.TeamID, "", `preview_of_id IS NULL AND uuid=$2
 AND EXISTS (SELECT 1 FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE p.node_workload_id=node_workloads.id AND n.node_cluster_id=$3)`, uuid, cluster.ID)
}
