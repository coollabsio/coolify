package clusterapplications

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
	"app/models"
)

// portRow is the API shape of a published port.
func portRow(port *models.NodePublishedPort) *apiwrite.Map {
	sources := []any{}
	if port.SourceCidrs != nil {
		if list, ok := port.SourceCidrs.Decode().([]any); ok {
			sources = append(sources, list...)
		}
	}
	spec := workload.PortSpec{Protocol: port.Protocol, Host: port.HostPort, Container: port.ContainerPort}
	return apiwrite.M("uuid", port.UUID, "protocol", port.Protocol, "container_port", port.ContainerPort,
		"host_port", port.HostPort, "source_cidrs", sources, "label", workload.PortLabel(spec))
}

// Ports lists the published ports of a cluster application.
func Ports(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read, isApplication)
	if err != nil {
		return nil, err
	}
	ports, err := models.List[models.NodePublishedPort](c.Ctx, "protocol, host_port", "node_workload_id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, port := range ports {
		list = append(list, portRow(port))
	}
	return apiwrite.JSON(200, list)
}

// PublishPort publishes a TCP or UDP port of a cluster application.
func PublishPort(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validate(in, []string{"protocol", "container_port", "host_port", "source_cidrs"},
		apiwrite.F("protocol", "nullable"), apiwrite.F("container_port", "required"),
		apiwrite.F("host_port", "nullable"), apiwrite.F("source_cidrs", "nullable")); err != nil {
		return nil, err
	}
	protocol := any("tcp")
	if in.Has("protocol") {
		protocol = in.Get("protocol")
	}
	hostPort := any("")
	if in.Has("host_port") {
		hostPort = in.Get("host_port")
	}
	sources := any([]any{})
	if in.Has("source_cidrs") {
		sources = in.Get("source_cidrs")
	}
	port, err := workload.PublishPort(c.Unit, found.ID, protocol, in.Get("container_port"), hostPort, sources, c.P)
	if err != nil {
		return nil, actionError(err)
	}
	return apiwrite.JSON(201, portRow(port))
}

// RemovePort closes a published port of a cluster application.
func RemovePort(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	port, err := models.First[models.NodePublishedPort](c.Ctx, "", "node_workload_id=$1 AND uuid=$2", found.ID, c.Param("port_uuid"))
	if err != nil {
		return nil, err
	}
	if port == nil {
		return nil, apiwrite.FailMessage(404, "Published port not found.")
	}
	if err := workload.RemovePort(c.Unit, port); err != nil {
		return nil, actionError(err)
	}
	return apiwrite.Message(200, "Port removed. The servers of the cluster close it without a redeploy.")
}
