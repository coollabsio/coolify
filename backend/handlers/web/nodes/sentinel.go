package nodes

import (
	"cmp"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/nodelink"
	"app/internal/nodesetup"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// Sentinel is NodeSentinelPage::props() for Node/Sentinel.
func Sentinel(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	status, err := sentinelProps(c, node)
	if err != nil {
		return nil, err
	}
	return renderPage(c, node, "Node/Sentinel", defaultTitle(node), inertia.P(
		"sentinel", inertia.Lazy(func() (any, error) { return status, nil }),
		"connectionPolls", 10,
		"actionUrl", c.Path("node.sentinel.actions", "node_uuid", node.UUID, "action", "__action__"),
	))
}

func sentinelProps(c *webauth.Context, node *models.Node) (inertia.Props, error) {
	upgrade, err := models.First[models.NodeOperation](c, "id DESC", "node_id=$1 AND command_type=$2", node.ID, nodeadmin.CommandType)
	if err != nil {
		return nil, err
	}
	release, err := nodeadmin.LatestRelease(c)
	if err != nil {
		return nil, err
	}
	var upgradeStatus any
	var upgradeVersion any
	var upgradeError any
	if upgrade != nil {
		upgradeStatus = upgrade.Status
		request, _ := upgrade.Request.Decode().(*apiwrite.Map)
		if request != nil {
			upgradeVersion = request.Get("version")
		}
		if upgrade.Error != nil {
			upgradeError = *upgrade.Error
		}
	}
	active := upgrade != nil && !(clusternode.Final(upgrade.Status) && upgrade.Status != clusternode.Uncertain)
	statusLabel, statusType := upgradeStatusText(upgradeStatus)
	connected := node.IsReachable
	lastHeartbeat := any(nil)
	heartbeatText := "Waiting for heartbeat"
	if connected && node.UpdatedAt != nil {
		lastHeartbeat = phptime.ISO(*node.UpdatedAt)
		heartbeatText = phptime.Ago(*node.UpdatedAt, c.App.Now())
	}
	installed := nodeadmin.RunningVersion(node)
	var latestLabel any
	upgradeAvailable := false
	if release != nil {
		latestLabel = nodeadmin.Label(release.Version, release.Image)
		upgradeAvailable = nodeadmin.NeedsUpgrade(node, release)
	}
	runningLabel := cmp.Or(nodeadmin.Label(installed, nodeadmin.InstalledImage(node)), "Unknown")
	transport := "Not connected"
	if connected {
		transport = "GRPC"
	}
	props := inertia.P(
		"isConnected", connected,
		"lastHeartbeat", lastHeartbeat,
		"details", inertia.P("Last heartbeat", heartbeatText, "Transport", transport, "Running version", runningLabel),
		"installedVersion", phpvalue.OrNil(installed),
		"latestVersion", latestLabel,
		"upgradeAvailable", upgradeAvailable,
		"upgradeActive", active,
		"upgradeStatusLabel", statusLabel,
	)
	var management any
	if admin(c, node.TeamID) {
		var lastUpgrade any
		if upgrade != nil {
			version := "unknown"
			if upgradeVersion != nil {
				version = apiwrite.String(upgradeVersion)
			}
			lastUpgrade = inertia.P("version", version, "status", statusLabel, "type", statusType, "error", upgradeError)
		}
		controlEndpoint := "Not connected"
		if connected {
			controlEndpoint = "Connected"
		}
		coolifyEndpoint := "Not set"
		if node.SentinelURL != nil && *node.SentinelURL != "" {
			coolifyEndpoint = *node.SentinelURL
		}
		trustBundle := "Unknown"
		if node.FluxTrustBundleVersion != nil {
			trustBundle = fmt.Sprint(*node.FluxTrustBundleVersion)
		}
		var trustError any
		if node.FluxTrustBundleError != nil && *node.FluxTrustBundleError != "" {
			trustError = *node.FluxTrustBundleError
		}
		var certificate any
		if c.User.InstanceAdmin() {
			cert, err := certificateProps(c)
			if err != nil {
				return nil, err
			}
			certificate = cert
		}
		management = inertia.P(
			"reconnectTimeout", phptime.InWords(int64(nodeadmin.ReconnectTimeoutSeconds()), 2),
			"lastUpgrade", lastUpgrade,
			"coolifyEndpoint", coolifyEndpoint,
			"controlEndpoint", controlEndpoint,
			"trustBundle", trustBundle,
			"trustBundleError", trustError,
			"certificate", certificate,
		)
	}
	props = append(props, inertia.Prop{Name: "management", Value: management})
	return props, nil
}

func upgradeStatusText(status any) (any, string) {
	text, _ := status.(string)
	if text == "" {
		return nil, "warning"
	}
	var label string
	switch text {
	case "queued", "dispatched":
		label = "Queued"
	case "running":
		label = "Installing"
	case "verifying":
		label = "Waiting for reconnect"
	case "succeeded":
		label = "Succeeded"
	case "failed", "timed_out":
		label = "Failed"
	case "cancelled":
		label = "Cancelled"
	case "uncertain":
		label = "Uncertain"
	default:
		return nil, "warning"
	}
	kind := "warning"
	switch text {
	case "succeeded":
		kind = "success"
	case "failed", "timed_out":
		kind = "error"
	case "cancelled":
		kind = "neutral"
	}
	return label, kind
}

func certificateProps(c *webauth.Context) (inertia.Props, error) {
	certificate, err := models.First[models.FluxCertificate](c, "id DESC", "state='active'")
	if err != nil {
		return nil, err
	}
	var expiresAt, expiresOn, expiresIn any
	if certificate != nil {
		at := certificate.ValidUntil
		expiresAt = phptime.ISO(at)
		expiresOn = at.UTC().Format("Jan 2, 2006")
		expiresIn = phptime.Ago(at, c.App.Now())
	}
	return inertia.P("expiresAt", expiresAt, "expiresOn", expiresOn, "expiresIn", expiresIn,
		"renewBeforeDays", 30, "trustUrl", c.Path("settings.node-trust")), nil
}

// SentinelAction is NodeSentinelPage::action().
func SentinelAction(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	if err := requireAdmin(c, node); err != nil {
		return nil, err
	}
	action := c.Params["action"]
	switch action {
	case "test":
		version, latency, err := nodeadmin.TestConnection(c, clusternode.Link(), node)
		if err != nil {
			return nodeActionError(c, err)
		}
		text := fmt.Sprintf("Flux connection test succeeded. Sentinel %s responded in %d ms.", version, latency)
		return actionAnswer(c, true, successToast(text))
	case "upgrade":
		err := c.Write(func(u *apiwrite.Unit) error {
			operation, err := nodeadmin.Start(u, node, &c.User.ID)
			if err != nil {
				return err
			}
			u.Dispatch(nodeadmin.Job(operation.ID))
			return nil
		})
		if err != nil {
			return nodeActionError(c, err)
		}
		return actionAnswer(c, true, successToast("Sentinel upgrade queued."))
	case "restart":
		if err := nodeadmin.RestartSentinel(c, c.Acting(), node); err != nil {
			return nodeActionError(c, err)
		}
		return actionAnswer(c, true, successToast("Host Sentinel restarted."))
	case "install":
		if err := nodesetup.InstallSentinel(c, c.Acting(), node); err != nil {
			return nodeActionError(c, err)
		}
		return actionAnswer(c, true, successToast("Host Sentinel installed and started."))
	case "repair-trust":
		if err := nodeadmin.RepairTrust(c, c.Acting(), node); err != nil {
			return nodeActionError(c, err)
		}
		return actionAnswer(c, true, successToast("Sentinel Flux trust repaired."))
	case "rotate-token":
		if err := nodeadmin.RotateToken(c, c.Acting(), node); err != nil {
			return nodeActionError(c, err)
		}
		return actionAnswer(c, true, successToast("Sentinel token rotated. The previous token no longer works."))
	case "renew-certificate":
		if !c.User.InstanceAdmin() {
			return nil, webauth.Forbidden
		}
		err := c.Write(func(u *apiwrite.Unit) error {
			_, err := nodelink.RenewCertificate(u.Ctx, u.Crypt)
			return err
		})
		if err != nil {
			return actionAnswer(c, false, errorToast(err.Error()))
		}
		return actionAnswer(c, true, successToast("Flux TLS certificate renewed."))
	}
	return nil, webauth.NotFound
}
