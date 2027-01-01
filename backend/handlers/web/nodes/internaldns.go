package nodes

import (
	"app/internal/apiwrite"
	"context"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
	"app/models"
)

var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9-]{1,63}$`)

// InternalDNS is NodeInternalDnsPage::props() for Node/InternalDns.
func InternalDNS(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	return renderPage(c, node, "Node/InternalDns", "Internal DNS | "+phpvalue.Shorten(node.Name, 24)+" | Coolify", inertia.P(
		"records", inertia.Lazy(func() (any, error) { return dnsRecords(c, node) }),
	))
}

type dnsEndpoint struct {
	Hostname    string
	OwnerNodeIP string
	ContainerIP string
	State       string
	Health      string
	UpdatedAt   int64
	ExpiresAt   int64
}

func dnsRecords(c *webauth.Context, node *models.Node) (inertia.Props, error) {
	names := map[string]string{}
	if node.NodeClusterID != nil {
		members, err := models.ListOwned[models.Node](c, node.TeamID, "id", "node_cluster_id=$2", *node.NodeClusterID)
		if err != nil {
			return nil, err
		}
		for _, member := range members {
			if member.WireGuardIP != nil {
				names[*member.WireGuardIP] = member.Name
			}
		}
	}
	endpoints, loadErr := readEndpoints(c, c.Acting(), node)
	endpointProps := []inertia.Props{}
	for _, endpoint := range endpoints {
		when := timeUnix(endpoint.UpdatedAt)
		server := names[endpoint.OwnerNodeIP]
		if server == "" {
			server = "Unknown server"
		}
		endpointProps = append(endpointProps, inertia.P(
			"hostname", endpoint.Hostname,
			"address", endpoint.ContainerIP,
			"server", server,
			"serverAddress", endpoint.OwnerNodeIP,
			"badge", dnsBadge(endpoint, c.App.Now().Unix()),
			"updatedAt", phptime.ISO(when),
			"updated", phptime.Ago(when, c.App.Now()),
		))
	}
	var errorValue any
	if loadErr != nil {
		errorValue = loadErr.Error()
	}
	return inertia.P("error", errorValue, "endpoints", endpointProps), nil
}

func timeUnix(seconds int64) time.Time { return time.Unix(seconds, 0).UTC() }

func dnsBadge(endpoint dnsEndpoint, now int64) inertia.Props {
	health := endpoint.Health
	if endpoint.ExpiresAt <= now {
		health = "expired"
	}
	if health == "" {
		health = "unknown"
	}
	status := health
	if health == "unknown" {
		status = endpoint.State
		if status == "" {
			status = "unknown"
		}
	}
	kind := "warning"
	switch status {
	case "healthy", "running":
		kind = "success"
	case "expired", "unhealthy":
		kind = "error"
	}
	return inertia.P("status", apiwrite.Title(status), "type", kind)
}

type endpointError string

func (e endpointError) Error() string { return string(e) }

func readEndpoints(ctx context.Context, s *apiwrite.Service, node *models.Node) ([]dnsEndpoint, error) {
	sql := "SELECT workload_id, namespace, owner_node_ip, container_ip, state, health, updated_at, expires_at FROM workload_endpoints ORDER BY namespace, workload_id"
	command := "/usr/local/bin/corrosion query --config /etc/corrosion/config.toml " + remote.Quote(sql)
	out, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{command}, remote.Opts{Timeout: 30 * time.Second, DisableMultiplexing: true})
	if err != nil {
		return nil, endpointError("Could not read internal DNS records from this Node.")
	}
	return parseEndpoints(out.Text), nil
}

func parseEndpoints(output string) []dnsEndpoint {
	out := []dnsEndpoint{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "|")
		if len(fields) != 8 {
			continue
		}
		workload, namespace, ownerIP, containerIP, state, health, updated, expires := fields[0], fields[1], fields[2], fields[3], fields[4], fields[5], fields[6], fields[7]
		if !validDNSPart(workload) || !validDNSPart(namespace) || !validIPv4(ownerIP) || !validIPv4(containerIP) || !allDigits(updated) || !allDigits(expires) {
			continue
		}
		updatedAt, _ := strconv.ParseInt(updated, 10, 64)
		expiresAt, _ := strconv.ParseInt(expires, 10, 64)
		out = append(out, dnsEndpoint{Hostname: workload + "." + namespace + ".coolify.internal", OwnerNodeIP: ownerIP, ContainerIP: containerIP,
			State: state, Health: health, UpdatedAt: updatedAt, ExpiresAt: expiresAt})
	}
	return out
}

func validDNSPart(text string) bool {
	return dnsLabel.MatchString(text) && !strings.HasPrefix(text, "-") && !strings.HasSuffix(text, "-")
}

func validIPv4(text string) bool {
	ip := net.ParseIP(text)
	return ip != nil && ip.To4() != nil
}

func allDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
