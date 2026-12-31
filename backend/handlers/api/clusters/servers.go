package clusters

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/models"
)

// AddServer is POST /clusters/{uuid}/servers.
func AddServer(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validate(in, []string{"server_uuid"}, apiwrite.F("server_uuid", "required", "string")); err != nil {
		return nil, err
	}
	node, err := models.FirstOwned[models.Node](c.Ctx, cluster.TeamID, "", "node_cluster_id IS NULL AND uuid=$2", in.Text("server_uuid"))
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, apiwrite.InvalidField("server_uuid", "Select a server of the team that is in no cluster.")
	}
	if err := clusteradmin.AssignNode(c.Unit, cluster, node); err != nil {
		return nil, answer(err)
	}
	if cluster, err = findCluster(c); err != nil {
		return nil, err
	}
	body, err := clusterResponse(c, cluster)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, body)
}

// RemoveServer is DELETE /clusters/{uuid}/servers/{server_uuid}.
func RemoveServer(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	node, err := models.FirstOwned[models.Node](c.Ctx, cluster.TeamID, "", "node_cluster_id=$2 AND uuid=$3", cluster.ID, c.Param("server_uuid"))
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Server not found in this cluster.")
	}
	if err := waiting(c); err != nil {
		return nil, err
	}
	if err := clusteradmin.RemoveNode(c.Ctx, c.Acting(), clusternode.Link(), cluster, node, true); err != nil {
		return nil, answer(err)
	}
	if cluster, err = findCluster(c); err != nil {
		return nil, err
	}
	body, err := clusterResponse(c, cluster)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, body)
}
