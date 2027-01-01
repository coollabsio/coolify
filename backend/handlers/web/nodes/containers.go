package nodes

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const podmanVolumePrefix = "coolify-vol-"

// Containers is NodeContainersPage::props() for Node/Containers.
func Containers(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	containers, err := containerProps(c, node)
	if err != nil {
		return nil, err
	}
	return renderPage(c, node, "Node/Containers", defaultTitle(node), inertia.P(
		"containers", containers,
		"orphanVolumes", inertia.Lazy(func() (any, error) { return orphanVolumes(c, node) }),
		"refreshUrl", c.Path("node.containers.refresh", "node_uuid", node.UUID),
	))
}

func containerProps(c *webauth.Context, node *models.Node) ([]inertia.Props, error) {
	rows, err := models.List[models.NodeContainer](c, "name", "node_id=$1", node.ID)
	if err != nil {
		return nil, err
	}
	out := make([]inertia.Props, 0, len(rows))
	for _, container := range rows {
		stateType := "warning"
		if container.State == "running" {
			stateType = "success"
		}
		ownershipType := "neutral"
		switch container.ManagementState {
		case "managed":
			ownershipType = "success"
		case "unrecognized":
			ownershipType = "warning"
		}
		var image any
		if container.Image != "" {
			image = container.Image
		}
		out = append(out, inertia.P(
			"uuid", container.UUID,
			"name", container.Name,
			"runtimeId", strLimit(container.RuntimeID, 20),
			"image", image,
			"state", apiwrite.Title(container.State),
			"stateType", stateType,
			"ownership", apiwrite.Title(container.ManagementState),
			"ownershipType", ownershipType,
		))
	}
	return out, nil
}

func orphanVolumes(c *webauth.Context, node *models.Node) ([]string, error) {
	names := []string{}
	if node.VolumeInventory != nil {
		if list, ok := node.VolumeInventory.Decode().([]any); ok {
			for _, item := range list {
				if name, ok := item.(string); ok && strings.HasPrefix(name, podmanVolumePrefix) {
					names = append(names, name)
				}
			}
		}
	}
	if len(names) == 0 {
		return []string{}, nil
	}
	uuids := make([]string, 0, len(names))
	for _, name := range names {
		uuids = append(uuids, strings.TrimPrefix(name, podmanVolumePrefix))
	}
	type idRow struct {
		UUID string `db:"uuid"`
	}
	volumes, err := models.Select[idRow](c, `SELECT uuid FROM node_volumes v WHERE team_id=$1 AND uuid=ANY($2)
 AND (node_id=$3 OR EXISTS(SELECT 1 FROM node_volume_copies c WHERE c.node_volume_id=v.id AND c.node_id=$3 AND c.podman_name IS NULL))`,
		node.TeamID, uuids, node.ID)
	if err != nil {
		return nil, err
	}
	type nameRow struct {
		Name *string `db:"podman_name"`
	}
	copies, err := models.Select[nameRow](c, `SELECT c.podman_name FROM node_volume_copies c WHERE c.node_id=$1 AND c.podman_name=ANY($2)
 AND EXISTS(SELECT 1 FROM node_volumes v WHERE v.id=c.node_volume_id AND v.team_id=$3)`, node.ID, names, node.TeamID)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, row := range volumes {
		known[podmanVolumePrefix+row.UUID] = true
	}
	for _, row := range copies {
		if row.Name != nil {
			known[*row.Name] = true
		}
	}
	out := []string{}
	for _, name := range names {
		if !known[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// ContainersRefresh is NodeContainersPage::refresh().
func ContainersRefresh(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	if err := requireAdmin(c, node); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(c, 12*time.Second)
	defer cancel()
	if err := workload.RefreshContainers(ctx, c.Acting(), clusternode.Link(), node); err != nil {
		return nodeActionError(c, err)
	}
	count, err := models.Count[models.NodeContainer](c, "node_id=$1", node.ID)
	if err != nil {
		return nil, err
	}
	label := "containers"
	if count == 1 {
		label = "container"
	}
	return actionAnswer(c, true, resources.Toast{Type: "success", Title: "Success", Text: "Container inventory refreshed. " + strconv.Itoa(count) + " " + label + " found."})
}
