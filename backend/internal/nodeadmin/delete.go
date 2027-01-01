package nodeadmin

import (
	"context"
	"strconv"

	"app/internal/apiwrite"
	"app/models"
)

func init() {
	// PHP syncs the development ingress target and the managed DNS records of the cluster here. A Node in a cluster cannot be
	// deleted, so neither change applies. The saved hook of clusternode covers the other one.
	apiwrite.RegisterHook("node", "deleted", func(*apiwrite.Unit, *apiwrite.Record) error { return nil })
}

// InUseError is DeleteNode::IN_USE_ERROR.
const InUseError = "Remove this server from its cluster and move or delete its applications before deleting it."

// VolumeData is DeleteNode::dataOn().
type VolumeData struct {
	Volumes int `json:"volumes"`
	Copies  int `json:"copies"`
}

// DataOn is DeleteNode::dataOn().
func DataOn(ctx context.Context, node *models.Node) (data VolumeData, err error) {
	data = VolumeData{}
	found, err := models.Count[models.NodeVolume](ctx, "node_id=$1", node.ID)
	if err != nil {
		return data, err
	}
	data.Volumes = found
	found, err = models.Count[models.NodeVolumeCopy](ctx, "node_id=$1", node.ID)
	if err != nil {
		return data, err
	}
	data.Copies = found
	return data, nil
}

// DataError is DeleteNode::dataError().
func DataError(volumes, copies int) string {
	volumeWord := "volumes"
	if volumes == 1 {
		volumeWord = "volume"
	}
	copyWord := "copies"
	if copies == 1 {
		copyWord = "copy"
	}
	return "This server still holds " + strconv.Itoa(volumes) + " " + volumeWord + " and " + strconv.Itoa(copies) + " volume " + copyWord + ". " +
		"Move or delete them first. If the server is gone for good, use the forced delete: the data then stays on the server, and Coolify cannot remove it."
}

// Delete is DeleteNode::handle(). It deletes the Node record under its row lock. source is "ui" or "api" for the audit log.
func Delete(u *apiwrite.Unit, nodeID int64, force bool, source string) error {
	node, err := models.Lock[models.Node](u.Ctx, nodeID)
	if err != nil {
		return err
	}
	if node == nil {
		return Refusal(InUseError)
	}
	workloads, err := models.Exists[models.NodeWorkload](u.Ctx, "id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$1)", node.ID)
	if err != nil {
		return err
	}
	if node.NodeClusterID != nil || workloads {
		return Refusal(InUseError)
	}
	data, err := DataOn(u.Ctx, node)
	if err != nil {
		return err
	}
	if data.Volumes+data.Copies > 0 {
		if !force {
			return Refusal(DataError(data.Volumes, data.Copies))
		}
		if err := u.Audit(source+".node.force_deleted", apiwrite.M("team_id", node.TeamID, "node_uuid", node.UUID, "node_name", node.Name,
			"volumes", data.Volumes, "volume_copies", data.Copies,
			"note", "The volume data stays on the server. Coolify cannot remove it after the delete."), "warning"); err != nil {
			return err
		}
	}
	return models.Delete(u.Ctx, node)
}
