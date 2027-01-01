package settings

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodetrust"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/workload"
)

// NodeTrust is the Cluster trust page: the rotation of the instance-wide CA and the trust bundle of each Node.
// Only an instance admin sees it, and it exists only while Nodes are enabled.
func NodeTrust(c *webauth.Context) (*webauth.Response, error) {
	if err := requireNodesEnabled(c); err != nil {
		return nil, err
	}
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	status, err := nodetrust.ReadStatus(c, c.Acting())
	if err != nil {
		return nil, err
	}
	stepURLs := inertia.Props{}
	for _, step := range nodetrust.Steps {
		stepURLs = append(stepURLs, inertia.Prop{Name: step, Value: c.Path("settings.node-trust.step", "step", step)})
	}
	return c.Render("Settings/FluxTrust", inertia.P(
		"title", "Cluster Trust | Coolify",
		"trust", fluxTrustPage(status),
		"stepUrls", stepURLs,
	))
}

// LegacyNodeTrust is Route::permanentRedirect('/settings/node-trust', '/settings/cluster-trust').
func LegacyNodeTrust(c *webauth.Context) (*webauth.Response, error) {
	response := c.Redirect(c.Path("settings.node-trust"))
	response.Status = http.StatusMovedPermanently
	response.Header.Set("Cache-Control", "private")
	return response, nil
}

// NodeTrustStep runs one action of the Cluster trust page and answers the toast of ModalConfirmation.svelte.
func NodeTrustStep(c *webauth.Context) (*webauth.Response, error) {
	if err := requireNodesEnabled(c); err != nil {
		return nil, err
	}
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	step := c.Params["step"]
	if !slices.Contains(nodetrust.Steps, step) {
		return nil, webauth.NotFound
	}
	userID := c.User.ID
	message, err := nodetrust.RunStep(c, c.Acting(), step, &userID)
	if err != nil {
		var refusal *workload.Refusal
		if !errors.As(err, &refusal) {
			return nil, err
		}
		return c.JSON(http.StatusOK, inertia.P("toast", webshell.TitledToast("error", "Error", phpvalue.EscapeHTML(refusal.Message))))
	}
	return c.JSON(http.StatusOK, inertia.P("toast", webshell.TitledToast("success", "Success", message)))
}

func requireNodesEnabled(c *webauth.Context) error {
	enabled, err := clusternode.Enabled(c)
	if err != nil {
		return err
	}
	if !enabled {
		return webauth.NotFound
	}
	return nil
}

func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableBool(value *bool) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableInt(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

// fluxTrustPage is App\Support\FluxTrustPage::data().
func fluxTrustPage(status nodetrust.Status) inertia.Props {
	var rotationStatus any
	inProgress := false
	rotationStatusText := ""
	blocking := status.Blocking
	nextStep := ""
	if status.Rotation != nil {
		rotationStatus = status.Rotation.Status
		rotationStatusText = status.Rotation.Status
		inProgress = status.Rotation.InProgress
	}
	if status.NextStep != nil {
		nextStep = *status.NextStep
	}

	statusLabel := "No rotation"
	statusType := "neutral"
	switch rotationStatusText {
	case nodetrust.RotationDistributing:
		statusLabel, statusType = "Distributing dual-CA bundle", "warning"
	case nodetrust.RotationSwitched:
		statusLabel, statusType = "Switched to new CA", "warning"
	case nodetrust.RotationRetiring:
		statusLabel, statusType = "Retiring old CA", "warning"
	case nodetrust.RotationCompleted:
		statusLabel, statusType = "Completed", "success"
	case nodetrust.RotationCancelling:
		statusLabel, statusType = "Cancelling", "warning"
	case nodetrust.RotationCancelled:
		statusLabel, statusType = "Cancelled", "neutral"
	default:
		if rotationStatus != nil {
			statusLabel, statusType = "No rotation", "warning"
		}
	}

	var nextStepValue any
	var nextStepLabel any
	actions := []string{}
	if nextStep != "" {
		nextStepValue = nextStep
	}
	switch nextStep {
	case "switch":
		nextStepLabel = "Switch to new CA"
		actions = []string{
			"Coolify issues a new Flux certificate signed by the new CA.",
			"Flux restarts and every Sentinel reconnects with the dual-CA bundle.",
			"If Flux does not serve the new certificate, the previous certificate is restored.",
		}
	case "retire":
		nextStepLabel = "Start retirement"
		actions = []string{"Cluster servers receive a trust bundle with the new CA only."}
	case "complete":
		nextStepLabel = "Retire old CA"
		actions = []string{"The old CA is retired and its private key is erased."}
	case "finish_cancel":
		nextStepLabel = "Finish cancel"
		actions = []string{"The cancelled rotation is closed."}
	}

	var lastError any
	var forced bool
	if status.Rotation != nil {
		if status.Rotation.LastError != nil && *status.Rotation.LastError != "" {
			lastError = *status.Rotation.LastError
		}
		forced = status.Rotation.SwitchForced || status.Rotation.CompletionForced
	}

	nodes := make([]inertia.Props, 0, len(status.Nodes))
	pending, acknowledged := 0, 0
	for _, node := range status.Nodes {
		if node.Acknowledged {
			acknowledged++
		} else {
			pending++
		}
		nodes = append(nodes, inertia.P(
			"uuid", node.UUID, "name", node.Name, "team", nullableString(node.Team),
			"is_usable", node.IsUsable, "connected", node.Connected,
			"supports_update", nullableBool(node.SupportsUpdate), "version", nullableInt(node.Version),
			"acknowledged", node.Acknowledged, "acknowledged_at", nullableString(node.AcknowledgedAt),
			"error", nullableString(node.Error), "blocking", node.Blocking,
		))
	}

	var guide any
	if inProgress {
		if value := trustGuide(nextStep, blocking); value != nil {
			guide = *value
		}
	}

	return inertia.P(
		"bundleVersion", status.BundleVersion,
		"inProgress", inProgress,
		"rotationStatus", rotationStatus,
		"statusLabel", statusLabel,
		"statusType", statusType,
		"nextStep", nextStepValue,
		"nextStepLabel", nextStepLabel,
		"nextStepActions", actions,
		"blocking", blocking,
		"pending", pending,
		"acknowledged", acknowledged,
		"lastError", lastError,
		"forced", forced,
		"guide", guide,
		"nodes", nodes,
	)
}

func trustGuide(nextStep string, blocking int) *inertia.Props {
	serverHas := "has"
	servers := fmt.Sprintf("%d cluster server %s", blocking, serverHas)
	if blocking != 1 {
		servers = fmt.Sprintf("%d cluster servers have", blocking)
	}
	var title, text, kind string
	switch {
	case nextStep == "switch" && blocking == 0:
		title, text, kind = "Step 1 of 3: Ready to switch",
			"Every cluster server trusts the old and the new CA. Click Switch to new CA to move Flux to the new certificate.", "success"
	case nextStep == "switch":
		title, text, kind = "Step 1 of 3: Waiting for servers",
			servers+" not acknowledged the trust bundle yet. Wait, click Retry delivery, or run Repair trust on the server. Force the switch only if you accept that the server loses its connection.", "warning"
	case nextStep == "retire":
		title, text, kind = "Step 2 of 3: Remove the old CA from servers",
			"Flux uses the new certificate now. Click Start retirement to send the cluster servers a trust bundle with the new CA only.", "info"
	case nextStep == "complete" && blocking == 0:
		title, text, kind = "Step 3 of 3: Ready to finish",
			"Every cluster server trusts only the new CA. Click Retire old CA to erase the old CA and finish the rotation.", "success"
	case nextStep == "complete":
		title, text, kind = "Step 3 of 3: Waiting for servers",
			servers+" not acknowledged the new trust bundle yet. Wait, click Retry delivery, or run Repair trust on the server.", "warning"
	case nextStep == "finish_cancel" && blocking == 0:
		title, text, kind = "Ready to finish the cancel",
			"Every cluster server trusts only the old CA again. Click Finish cancel to close the rotation.", "success"
	case nextStep == "finish_cancel":
		title, text, kind = "Cancelling: waiting for servers",
			servers+" not acknowledged the old trust bundle yet. Wait, click Retry delivery, or run Repair trust on the server.", "warning"
	default:
		return nil
	}
	value := inertia.P("title", title, "text", text, "type", kind)
	return &value
}
