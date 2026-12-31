package clusters

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

var webFields = map[string]string{
	"wireguard_interface":            "wireguardInterface",
	"wireguard_port":                 "wireguardPort",
	"cpu_pressure_threshold":         "cpuPressureThreshold",
	"memory_pressure_threshold":      "memoryPressureThreshold",
	"disk_pressure_threshold":        "diskPressureThreshold",
	"resource_stale_after_minutes":   "resourceStaleAfterMinutes",
	"failover_delay_seconds":         "failoverDelaySeconds",
	"is_failover_paused":             "isFailoverPaused",
	"image_storage":                  "imageStorage",
	"image_repository":               "imageRepository",
	"image_registry_credential_uuid": "imageRegistryCredentialUuid",
	"source":                         "firewallSourceUuid",
	"source_type":                    "firewallSourceUuid",
	"destination":                    "firewallDestinationUuid",
	"protocol":                       "firewallProtocol",
	"port":                           "firewallPort",
}

func webErrors(invalid *clusteradmin.Invalid) error {
	errs := apiwrite.NewErrors()
	for _, item := range invalid.Errors {
		field := item.Field
		if mapped, ok := webFields[field]; ok {
			field = mapped
		}
		errs.Add(field, item.Message)
	}
	return webauth.Errors(errs)
}

func toast(c *webauth.Context, kind, text string, data inertia.Props) (*webauth.Response, error) {
	return resources.Toasts(c, data, resources.Toast{Type: kind, Title: phpvalue.UCFirst(kind), Text: phpvalue.EscapeHTML(text)})
}

func actionError(c *webauth.Context, err error, data inertia.Props) (*webauth.Response, error) {
	if invalid, ok := errors.AsType[*clusteradmin.Invalid](err); ok {
		return nil, webErrors(invalid)
	}
	if refusal, ok := errors.AsType[clusteradmin.Refusal](err); ok {
		return toast(c, "error", string(refusal), data)
	}
	return nil, err
}

// adminCluster loads the cluster of an action for an admin of its team.
func adminCluster(c *webauth.Context) (*models.NodeCluster, error) {
	if err := requireInUse(c); err != nil {
		return nil, err
	}
	cluster, err := find(c, c.Params["cluster_uuid"], false)
	if err == nil && !admin(c, cluster.TeamID) {
		err = webauth.Forbidden
	}
	return cluster, err
}

// adminClusterEnabled is adminCluster for the actions that add something to a cluster.
func adminClusterEnabled(c *webauth.Context) (*models.NodeCluster, error) {
	if err := requireEnabled(c); err != nil {
		return nil, err
	}
	return adminCluster(c)
}

// numberValue is ClusterActionController::number(): an integer as an integer, or the text when it is not one.
func numberValue(value any) any {
	if value == nil {
		return nil
	}
	if number, ok := apiwrite.FilterInt(value); ok {
		return number
	}
	switch v := value.(type) {
	case string:
		return v
	case bool:
		if v {
			return "1"
		}
		return ""
	default:
		return apiwrite.String(v)
	}
}

func SaveSettings(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	values := apiwrite.Input{Map: apiwrite.M(
		"name", in.Get("name"), "description", in.Get("description"), "cidr", in.Get("cidr"),
		"wireguard_interface", in.Get("wireguardInterface"), "wireguard_port", numberValue(in.Get("wireguardPort")),
	)}
	err = c.Write(func(u *apiwrite.Unit) error {
		_, err := clusteradmin.SaveSettings(u, cluster, values)
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return toast(c, "success", "Cluster settings saved.", nil)
}

func SavePressurePolicy(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	values := apiwrite.Input{Map: apiwrite.M(
		"cpu_pressure_threshold", numberValue(in.Get("cpuPressureThreshold")),
		"memory_pressure_threshold", numberValue(in.Get("memoryPressureThreshold")),
		"disk_pressure_threshold", numberValue(in.Get("diskPressureThreshold")),
		"resource_stale_after_minutes", numberValue(in.Get("resourceStaleAfterMinutes")),
	)}
	err = c.Write(func(u *apiwrite.Unit) error {
		_, err := clusteradmin.SavePressurePolicy(u, cluster, values)
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return toast(c, "success", "Deployment pressure policy saved.", nil)
}

func SaveFailover(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	values := apiwrite.Input{Map: apiwrite.M(
		"failover_delay_seconds", numberValue(in.Get("failoverDelaySeconds")),
		"is_failover_paused", in.Get("isFailoverPaused"),
	)}
	err = c.Write(func(u *apiwrite.Unit) error {
		_, err := clusteradmin.SaveFailover(u, cluster, values)
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return toast(c, "success", "Failover settings saved.", nil)
}

func SaveImageStorage(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	values := apiwrite.Input{Map: apiwrite.M(
		"image_storage", in.Get("imageStorage"), "image_repository", in.Get("imageRepository"),
		"image_registry_credential_uuid", in.Get("imageRegistryCredentialUuid"),
	)}
	changed := false
	err = c.Write(func(u *apiwrite.Unit) error {
		var err error
		changed, err = clusteradmin.SaveImageStorage(u, cluster, values)
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	text := "Image storage saved."
	if changed {
		text = "Image storage saved. Deploy each Git application again, so that its image is in the new storage."
	}
	return toast(c, "success", text, nil)
}

func ReconcileNetwork(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	queued := false
	err = c.Write(func(u *apiwrite.Unit) error {
		var err error
		queued, err = clusteradmin.ReconcileNetwork(u, cluster)
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	if !queued {
		return toast(c, "info", "Cluster network reconciliation is already running.", nil)
	}
	return toast(c, "success", "Cluster network reconciliation queued.", nil)
}

func RepairNetwork(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	if err := clusteradmin.RepairNetwork(c, c.Acting(), cluster); err != nil {
		return actionError(c, err, nil)
	}
	return toast(c, "success", "Cluster network state restored over SSH. Reconcile the network to verify current state.", nil)
}

func UpgradeSentinel(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	var nodes []*models.Node
	err = c.Write(func(u *apiwrite.Unit) error {
		var err error
		nodes, err = clusteradmin.UpgradeSentinel(u, cluster, c.User.ID)
		return err
	})
	if err != nil {
		return actionError(c, err, inertia.P("queued", false))
	}
	if len(nodes) == 0 {
		return toast(c, "info", "Sentinel is up to date on every server of this cluster.", inertia.P("queued", false))
	}
	return toast(c, "success", "Sentinel upgrade queued. Servers are upgraded one at a time.", inertia.P("queued", true))
}

func RotateIngressTLSKey(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		return clusteradmin.RotateIngressTLSKey(u, cluster)
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return toast(c, "success", "HTTPS key rotation started. The issuer seals the certificates again and orders new ones.", nil)
}

func AssignNode(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminClusterEnabled(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	errs := in.Validate(apiwrite.Messages{"attributes.nodeUuid": "server"}, apiwrite.F("nodeUuid", "required", "string"))
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	nodeUuid := in.Text("nodeUuid")
	node, err := models.FirstOwned[models.Node](c, cluster.TeamID, "", "node_cluster_id IS NULL AND uuid=$2", nodeUuid)
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, webauth.Missing("Node")
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		return clusteradmin.AssignNode(u, cluster, node)
	})
	if err != nil {
		return actionError(c, err, inertia.P("assigned", false))
	}
	return toast(c, "success", "Server assigned to the cluster.", inertia.P("assigned", true))
}

func clusterNode(c *webauth.Context, cluster *models.NodeCluster) (*models.Node, error) {
	node, err := models.FirstOwned[models.Node](c, cluster.TeamID, "", "node_cluster_id=$2 AND uuid=$3", cluster.ID, c.Params["node_uuid"])
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, webauth.Missing("Node")
	}
	return node, nil
}

func enabledInput(c *webauth.Context) (bool, error) {
	in := c.Form()
	errs := in.Validate(nil, apiwrite.F("enabled", "required", "boolean"))
	if errs.Any() {
		return false, webauth.Errors(errs)
	}
	return in.Boolean("enabled", false), nil
}

func SetIngress(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	enabled, err := enabledInput(c)
	if err != nil {
		return nil, err
	}
	node, err := clusterNode(c, cluster)
	if err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		return clusteradmin.SetIngress(u, cluster, node, enabled)
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	text := "Ingress turned off for " + node.Name + "."
	if enabled {
		text = "Ingress turned on for " + node.Name + "."
	}
	return toast(c, "success", text, nil)
}

func SetBuilder(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	enabled, err := enabledInput(c)
	if err != nil {
		return nil, err
	}
	node, err := clusterNode(c, cluster)
	if err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		return clusteradmin.SetBuilder(u, cluster, node, enabled)
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	text := "Builds turned off for " + node.Name + "."
	if enabled {
		text = "Builds turned on for " + node.Name + "."
	}
	return toast(c, "success", text, nil)
}

func MakeTLSIssuer(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	node, err := clusterNode(c, cluster)
	if err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		return clusteradmin.SetTLSIssuer(u, cluster, node)
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return toast(c, "success", node.Name+" is now the certificate issuer.", nil)
}

func firewallAnswer(c *webauth.Context, cluster *models.NodeCluster, rule *models.NodeFirewallRule, created bool, sourceType, sourceUuid, destinationUuid string) (*webauth.Response, error) {
	data := inertia.P("rule", inertia.P("uuid", rule.UUID, "sourceType", sourceType, "sourceUuid", sourceUuid,
		"destinationUuid", destinationUuid, "protocol", rule.Protocol, "port", rule.Port), "canvasRules", nil)
	if created {
		rules, err := firewallCanvasRules(c, cluster)
		if err != nil {
			return nil, err
		}
		data = data.With("canvasRules", rules)
	}
	text := "The firewall rule already exists."
	if created {
		text = "Firewall rule added and reconciliation queued."
	}
	return toast(c, "success", text, data)
}

func firewallCanvasRules(ctx context.Context, cluster *models.NodeCluster) ([]inertia.Props, error) {
	members, err := clusteradmin.Nodes(ctx, cluster)
	if err != nil {
		return nil, err
	}
	workloads, err := clusteradmin.MeshWorkloads(ctx, cluster)
	if err != nil {
		return nil, err
	}
	rules, err := loadFirewallRules(ctx, cluster.ID)
	if err != nil {
		return nil, err
	}
	return firewallCanvasRulesData(ctx, cluster, rules, members, workloads)
}

func AddFirewallRule(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminClusterEnabled(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	protocol := in.Text("firewallProtocol")
	port := numberValue(in.Get("firewallPort"))
	if protocol == "icmp" {
		port = int64(0)
	}
	values := apiwrite.Input{Map: apiwrite.M(
		"firewallSourceUuid", in.Get("firewallSourceUuid"), "firewallDestinationUuid", in.Get("firewallDestinationUuid"),
		"firewallProtocol", in.Get("firewallProtocol"), "firewallPort", port,
	)}
	portRules := []any{"required", "integer", "between:1,65535"}
	if protocol == "icmp" {
		portRules = []any{"required", "integer", "in:0"}
	}
	errs := values.Validate(nil,
		apiwrite.F("firewallSourceUuid", "required", "string"),
		apiwrite.F("firewallDestinationUuid", "required", "string"),
		apiwrite.F("firewallProtocol", "required", "in:tcp,udp,icmp"),
		apiwrite.F("firewallPort", portRules...),
	)
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	source := values.Text("firewallSourceUuid")
	sourceType, sourceUuid, _ := strings.Cut(source, ":")
	destination := values.Text("firewallDestinationUuid")
	var rule *models.NodeFirewallRule
	created := false
	err = c.Write(func(u *apiwrite.Unit) error {
		var err error
		rule, created, err = clusteradmin.AddFirewallRule(u, cluster, sourceType, sourceUuid, destination, protocol, apiwrite.Int(port))
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return firewallAnswer(c, cluster, rule, created, sourceType, sourceUuid, destination)
}

func CreateFirewallRule(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	sourceType, sourceUuid := in.Text("sourceType"), in.Text("sourceUuid")
	destination := in.Text("destinationUuid")
	protocol := in.Text("protocol")
	port := apiwrite.Int(in.Get("port"))
	var rule *models.NodeFirewallRule
	created := false
	err = c.Write(func(u *apiwrite.Unit) error {
		var err error
		rule, created, err = clusteradmin.AddFirewallRule(u, cluster, sourceType, sourceUuid, destination, protocol, port)
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return firewallAnswer(c, cluster, rule, created, sourceType, sourceUuid, destination)
}

func RemoveFirewallRule(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	var rules []inertia.Props
	err = c.Write(func(u *apiwrite.Unit) error {
		rule, err := models.First[models.NodeFirewallRule](u.Ctx, "", "node_cluster_id=$1 AND uuid=$2", cluster.ID, c.Params["rule_uuid"])
		if err != nil {
			return err
		}
		if rule == nil {
			return webauth.Missing("NodeFirewallRule")
		}
		if err := clusteradmin.RemoveFirewallRule(u, cluster, rule); err != nil {
			return err
		}
		rules, err = firewallCanvasRules(u.Ctx, cluster)
		return err
	})
	if err != nil {
		return actionError(c, err, nil)
	}
	return toast(c, "success", "Firewall rule removed and reconciliation queued.", inertia.P("canvasRules", rules))
}

func Destroy(c *webauth.Context) (*webauth.Response, error) {
	cluster, err := adminCluster(c)
	if err != nil {
		return nil, err
	}
	if err := c.EnsurePassword(c.Input.String("password")); err != nil {
		return nil, err
	}
	if err := clusteradmin.DeleteCluster(c, c.Acting(), clusternode.Link(), cluster); err != nil {
		if refusal, ok := errors.AsType[clusteradmin.Refusal](err); ok {
			return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "error", "title", "Error",
				"description", phpvalue.EscapeHTML(string(refusal)))))
		}
		return actionError(c, err, nil)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("server.index")))
}
