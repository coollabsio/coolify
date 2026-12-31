package nodes

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// Workloads is NodeWorkloadsPage::props() for Node/Applications.
func Workloads(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	canUpdate := admin(c, node.TeamID)
	return renderPage(c, node, "Node/Applications", defaultTitle(node), inertia.P(
		"workloads", inertia.Lazy(func() (any, error) { return workloadRows(c, node, canUpdate) }),
		"actionUrl", c.Path("node.workloads.actions", "node_uuid", node.UUID, "action", "__action__"),
	))
}

func workloadRows(c *webauth.Context, node *models.Node, canUpdate bool) ([]inertia.Props, error) {
	list, err := models.Select[models.NodeWorkload](c, `SELECT DISTINCT w.* FROM node_workloads w JOIN node_workload_nodes p ON p.node_workload_id=w.id
 WHERE p.node_id=$1 AND w.team_id=$2 ORDER BY w.name, w.id`, node.ID, node.TeamID)
	if err != nil {
		return nil, err
	}
	workloadIDs := make([]int64, len(list))
	for i, item := range list {
		workloadIDs[i] = item.ID
	}
	containersByWorkload := map[int64][]*models.NodeContainer{}
	latestRevisions := map[int64]string{}
	latestOperation := map[int64]*models.NodeOperation{}
	environmentProject := map[int64][2]string{}
	if len(list) > 0 {
		containers, err := models.List[models.NodeContainer](c, "id", "node_id=$1 AND is_managed AND node_workload_id=ANY($2)", node.ID, workloadIDs)
		if err != nil {
			return nil, err
		}
		for _, container := range containers {
			if container.NodeWorkloadID != nil {
				containersByWorkload[*container.NodeWorkloadID] = append(containersByWorkload[*container.NodeWorkloadID], container)
			}
		}
		revisions, err := models.List[models.NodeWorkloadRevision](c, "id", "id IN (SELECT max(id) FROM node_workload_revisions WHERE node_workload_id=ANY($1) GROUP BY node_workload_id)", workloadIDs)
		if err != nil {
			return nil, err
		}
		for _, revision := range revisions {
			latestRevisions[revision.NodeWorkloadID] = revision.UUID
		}
		operations, err := models.Select[models.NodeOperation](c, `SELECT * FROM node_operations WHERE id IN
 (SELECT max(id) FROM node_operations WHERE node_id=$1 AND node_workload_id=ANY($2) GROUP BY node_workload_id)`, node.ID, workloadIDs)
		if err != nil {
			return nil, err
		}
		for _, operation := range operations {
			if operation.NodeWorkloadID != nil {
				latestOperation[*operation.NodeWorkloadID] = operation
			}
		}
		rows, err := models.Select[struct {
			ID          int64  `db:"id"`
			Project     string `db:"project_uuid"`
			Environment string `db:"environment_uuid"`
		}](c, `SELECT w.id, COALESCE(p.uuid,'') AS project_uuid, COALESCE(e.uuid,'') AS environment_uuid
 FROM node_workloads w LEFT JOIN environments e ON e.id=w.environment_id LEFT JOIN projects p ON p.id=e.project_id WHERE w.id=ANY($1)`, workloadIDs)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			environmentProject[row.ID] = [2]string{row.Project, row.Environment}
		}
	}

	var certificates map[string]apiwrite.Map
	if node.NodeClusterID != nil && config.Get().Nodes.ACMEDirectory != "" {
		members, err := models.List[models.Node](c, "id", "node_cluster_id=$1", *node.NodeClusterID)
		if err != nil {
			return nil, err
		}
		ingress, allTLS := len(members) > 0, true
		for _, member := range members {
			ingress = ingress && member.IsIngress
			supported, _ := clusternode.Supports(member, "ingress.tls.v1")
			allTLS = allTLS && supported
		}
		if ingress && allTLS {
			certificates = clusterCertificates(members)
		}
	}

	targets, err := moveTargets(c, node)
	if err != nil {
		return nil, err
	}

	var statuses map[int64]string
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		statuses, err = workload.Statuses(u, list...)
		return err
	}); err != nil {
		return nil, err
	}
	rows := make([]inertia.Props, 0, len(list))
	for _, item := range list {
		containers := containersByWorkload[item.ID]
		state, _, _ := strings.Cut(statuses[item.ID], ":")
		projectEnv := environmentProject[item.ID]
		var href any
		if projectEnv[0] != "" && projectEnv[1] != "" {
			href = c.Path("project.cluster-application.show", "project_uuid", projectEnv[0], "environment_uuid", projectEnv[1], "workload_uuid", item.UUID)
		}
		links, err := workloadLinks(c, item, certificates, projectEnv)
		if err != nil {
			return nil, err
		}
		statusType := stateBadgeType(state)
		isRunning := state == workload.Running || state == workload.Restarting
		var lastActivity any
		if operation := latestOperation[item.ID]; operation != nil {
			lastActivity = workloadLastActivity(c, node, operation, projectEnv, href != nil)
		}
		var actions any
		if canUpdate && latestRevisions[item.ID] != "" {
			actions = inertia.P(
				"revision", latestRevisions[item.ID],
				"isRunning", isRunning,
				"containerPresent", len(containers) > 0,
				"dnsName", phpvalue.OrEmpty(item.InternalDNSName),
				"moveTargets", targets,
			)
		}
		rows = append(rows, inertia.P(
			"uuid", item.UUID,
			"name", item.Name,
			"kind", workloadKind(item),
			"href", href,
			"status", apiwrite.Title(state),
			"statusType", statusType,
			"lastActivity", lastActivity,
			"links", links,
			"actions", actions,
		))
	}
	return rows, nil
}

func workloadKind(item *models.NodeWorkload) string {
	if item.DatabaseType != nil && *item.DatabaseType != "" {
		return "database"
	}
	return "application"
}

func stateBadgeType(state string) string {
	switch state {
	case "running":
		return "success"
	case "unknown":
		return "neutral"
	case "server offline":
		return "error"
	case "not deployed":
		return "neutral"
	}
	return "warning"
}

func clusterCertificates(members []*models.Node) map[string]apiwrite.Map {
	type report struct {
		at     int64
		values *apiwrite.Map
	}
	var selected *report
	for _, member := range members {
		if !member.IsIngress {
			continue
		}
		metadata := clusternode.Metadata(member)
		list, ok := metadata.Get("ingress_certificates").([]any)
		if !ok || list == nil {
			continue
		}
		at := apiwrite.Int(metadata.Get("ingress_certificates_at"))
		if selected == nil || at > selected.at {
			selected = &report{at: at, values: metadata}
		}
	}
	out := map[string]apiwrite.Map{}
	if selected == nil {
		return out
	}
	list, _ := selected.values.Get("ingress_certificates").([]any)
	for _, item := range list {
		if certificate, ok := item.(*apiwrite.Map); ok && certificate != nil {
			if host := apiwrite.String(certificate.Get("host")); host != "" {
				out[host] = *certificate
			}
		}
	}
	return out
}

func workloadLinks(c *webauth.Context, item *models.NodeWorkload, certificates map[string]apiwrite.Map, projectEnv [2]string) ([]inertia.Props, error) {
	rows := []inertia.Props{}
	if item.NodeStackID != nil {
		stack, err := models.FirstOwned[models.NodeStack](c, item.TeamID, "", "id=$2", *item.NodeStackID)
		if err != nil {
			return nil, err
		}
		if stack != nil && projectEnv[0] != "" && projectEnv[1] != "" && c.App.Serves("project.cluster-stack.show") {
			rows = append(rows, linkProps("Stack", "Open "+stack.Name,
				c.Path("project.cluster-stack.show", "project_uuid", projectEnv[0], "environment_uuid", projectEnv[1], "stack_uuid", stack.UUID), true, false, nil))
		}
	}
	if item.InternalDNSName != nil && *item.InternalDNSName != "" {
		text := *item.InternalDNSName + ".default.coolify.internal"
		rows = append(rows, linkProps("Internal mesh", text, "http://"+text, false, true, nil))
	} else {
		rows = append(rows, linkProps("Internal mesh", "Pending", "", true, true, nil))
	}
	if item.NodeStackID != nil {
		stack, err := models.FirstOwned[models.NodeStack](c, item.TeamID, "", "id=$2", *item.NodeStackID)
		if err == nil && stack != nil && item.StackService != nil {
			text := strings.ToLower(*item.StackService) + "." + stack.DNSLabel + ".coolify.internal"
			rows = append(rows, linkProps("Stack", text, "", false, true, nil))
		}
	}
	if item.DomainRoutes != nil {
		routes, _ := item.DomainRoutes.Decode().([]any)
		now := c.App.Now().Unix()
		for _, raw := range routes {
			route, ok := raw.(*apiwrite.Map)
			if !ok || route == nil {
				continue
			}
			host := apiwrite.String(route.Get("host"))
			path := apiwrite.String(route.Get("path"))
			scheme := apiwrite.String(route.Get("scheme"))
			certificate, known := certificates[host]
			servesHTTPS := scheme == "https" && known && apiwrite.Int(certificate.Get("not_after")) > now
			protocol := "http://"
			if servesHTTPS {
				protocol = "https://"
			}
			url := protocol + host + path
			rows = append(rows, linkProps("External", url, url, false, true, nil))
		}
	}
	return rows, nil
}

func linkProps(badge, text, href string, muted, external bool, service any) inertia.Props {
	var hrefValue any
	if href != "" {
		hrefValue = href
	}
	return inertia.P("badge", badge, "muted", muted, "text", text, "href", hrefValue, "external", external, "service", service)
}

func workloadLastActivity(c *webauth.Context, node *models.Node, operation *models.NodeOperation, projectEnv [2]string, hasRoute bool) inertia.Props {
	request := operationRequest(operation)
	action := operationActionLabel(operation, request, map[string]string{}, "", node.ID)
	var text, tone string
	switch operation.Status {
	case "succeeded":
		if phrase := succeededPhrases[action]; phrase != "" {
			text = phrase
		} else {
			text = action + " succeeded"
		}
		tone = "muted"
	case "queued", "dispatched":
		text, tone = action+" queued", "active"
	case "running", "verifying":
		text, tone = action+" started", "active"
	case "failed":
		text, tone = action+" failed", "error"
	case "timed_out":
		text, tone = action+" timed out", "error"
	case "uncertain":
		text, tone = action+" result uncertain", "warning"
	case "cancelled":
		text, tone = action+" cancelled", "muted"
	}
	var at *time.Time
	switch {
	case clusternode.Final(operation.Status):
		at = firstTime(operation.CompletedAt, operation.UpdatedAt, operation.CreatedAt)
	case slices.Contains(clusternode.Active, operation.Status):
		at = firstTime(operation.StartedAt, operation.CreatedAt)
	default:
		at = firstTime(operation.UpdatedAt, operation.CreatedAt)
	}
	now := c.App.Now()
	var timestamp any
	var ago string
	if at != nil {
		timestamp = phptime.ISO(*at)
		ago = phptime.Ago(*at, now)
	}
	var href any
	if isDeployment(operation.CommandType) && hasRoute {
		href = c.Path("project.cluster-application.deployment.show", "project_uuid", projectEnv[0], "environment_uuid", projectEnv[1],
			"workload_uuid", workloadUUID(operation, c), "deployment_uuid", operation.UUID)
	} else if operation.Status == "uncertain" {
		href = c.Path("node.activity", "node_uuid", node.UUID)
	}
	return inertia.P("text", text, "tone", tone, "time", ago, "timestamp", timestamp, "href", href)
}

func workloadUUID(operation *models.NodeOperation, c *webauth.Context) string {
	if operation.NodeWorkloadID != nil {
		if value, err := models.Value[models.NodeWorkload, string](c, "uuid", "id=$1", *operation.NodeWorkloadID); err == nil {
			return value
		}
	}
	return ""
}

func firstTime(values ...*time.Time) *time.Time {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func moveTargets(c *webauth.Context, node *models.Node) ([]inertia.Props, error) {
	out := []inertia.Props{}
	if node.NodeClusterID == nil {
		return out, nil
	}
	nodes, err := models.ListOwned[models.Node](c, node.TeamID, "name", "node_cluster_id=$2 AND id<>$3", *node.NodeClusterID, node.ID)
	if err != nil {
		return out, err
	}
	for _, target := range nodes {
		var description any
		if arch := workload.Architecture(target); arch != "" {
			description = arch
		}
		out = append(out, inertia.P("value", target.UUID, "label", target.Name, "description", description, "disabled", false))
	}
	return out, nil
}

// WorkloadsAction is NodeWorkloadsPage::action().
func WorkloadsAction(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	if err := requireAdmin(c, node); err != nil {
		return nil, err
	}
	action := c.Params["action"]
	in := c.Form()
	rules := []apiwrite.FieldRules{}
	switch action {
	case "deploy":
		rules = append(rules, apiwrite.F("revision", "required", "string", "max:255"))
	case "manage":
		rules = append(rules, apiwrite.F("workload", "required", "string", "max:255"))
		rules = append(rules, apiwrite.F("operation", "required", "string", "in:start,stop,restart,remove"))
	case "dns-name":
		rules = append(rules, apiwrite.F("workload", "required", "string", "max:255"))
	case "move":
		rules = append(rules, apiwrite.F("workload", "required", "string", "max:255"))
	default:
		return nil, webauth.NotFound
	}
	rules = append(rules, apiwrite.F("name", "nullable", "string"), apiwrite.F("target", "nullable", "string"))
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	switch action {
	case "deploy":
		return deployRevision(c, node, in.Text("revision"))
	case "manage":
		return manageWorkload(c, node, in.Text("workload"), in.Text("operation"))
	case "dns-name":
		return saveWorkloadDNS(c, node, in.Text("workload"), in.Text("name"))
	case "move":
		uuid := in.Text("workload")
		if in.Text("target") == "" {
			return nil, webauth.Fail("moveTargets."+uuid, "The target server field is required.")
		}
		return actionAnswer(c, false, errorToast("This action is not available in this version of Coolify yet."))
	}
	return nil, webauth.NotFound
}

func workloadOnNode(ctx context.Context, node *models.Node, uuid string) (*models.NodeWorkload, error) {
	return models.FirstOwned[models.NodeWorkload](ctx, node.TeamID, "", `uuid=$2 AND id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$3)`, uuid, node.ID)
}

func latestRevisionOnNode(ctx context.Context, node *models.Node, workloadUUID string) (*models.NodeWorkload, *models.NodeWorkloadRevision, error) {
	workload, err := workloadOnNode(ctx, node, workloadUUID)
	if err != nil || workload == nil {
		return nil, nil, err
	}
	revision, err := models.First[models.NodeWorkloadRevision](ctx, "id DESC", "node_workload_id=$1", workload.ID)
	return workload, revision, err
}

func deployRevision(c *webauth.Context, node *models.Node, revisionUUID string) (*webauth.Response, error) {
	type found struct {
		RevisionID int64 `db:"id"`
		WorkloadID int64 `db:"node_workload_id"`
		LatestID   int64 `db:"latest_id"`
	}
	rows, err := models.Select[found](c, `SELECT r.id, r.node_workload_id, (SELECT max(id) FROM node_workload_revisions WHERE node_workload_id=w.id) AS latest_id
 FROM node_workload_revisions r JOIN node_workloads w ON w.id=r.node_workload_id
 WHERE r.uuid=$1 AND w.team_id=$2 AND EXISTS(SELECT 1 FROM node_workload_nodes p WHERE p.node_workload_id=w.id AND p.node_id=$3) LIMIT 1`, revisionUUID, node.TeamID, node.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, webauth.Missing("NodeWorkloadRevision")
	}
	if rows[0].RevisionID != rows[0].LatestID {
		return actionAnswer(c, false, errorToast("This action is not available in this version of Coolify yet."))
	}
	deployment, err := workload.Deploy(c, c.Acting(), clusternode.Link(), rows[0].WorkloadID, &c.User.ID)
	if err != nil {
		return nodeActionError(c, err)
	}
	switch {
	case deployment.Operation != nil && deployment.Created:
		return actionAnswer(c, true, successToast("Workload deployment queued."))
	case deployment.Queued:
		return actionAnswer(c, true, resources.Toast{Type: "info", Title: "Info", Text: "Deployment queued. It starts after the running operation."})
	default:
		return actionAnswer(c, true, resources.Toast{Type: "info", Title: "Info", Text: "This workload already has an active operation."})
	}
}

func manageWorkload(c *webauth.Context, node *models.Node, workloadUUID, operation string) (*webauth.Response, error) {
	item, _, err := latestRevisionOnNode(c, node, workloadUUID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, webauth.Missing("NodeWorkload")
	}
	var changed *workload.Changed
	switch operation {
	case "start":
		changed, err = workload.Start(c, c.Acting(), item.ID, &c.User.ID)
	case "stop":
		changed, err = workload.Stop(c, c.Acting(), item.ID, &c.User.ID)
	case "restart":
		changed, err = workload.Restart(c, c.Acting(), item.ID, &c.User.ID)
	case "remove":
		changed, err = workload.RemoveContainer(c, c.Acting(), item.ID, &c.User.ID)
	}
	if err != nil {
		return nodeActionError(c, err)
	}
	if len(changed.Operations) == 0 && len(changed.Failures) > 0 {
		reason := changed.Failures[0]
		if _, after, ok := strings.Cut(reason, ": "); ok {
			reason = after
		}
		return actionAnswer(c, false, errorToast(reason))
	}
	toasts := []resources.Toast{}
	if len(changed.Failures) > 0 {
		reason := changed.Failures[0]
		if _, after, ok := strings.Cut(reason, ": "); ok {
			reason = after
		}
		toasts = append(toasts, resources.Toast{Type: "warning", Title: "Warning", Text: "Some replicas on this server were skipped: " + phpvalue.EscapeHTML(reason)})
	}
	kind := workloadKind(item)
	switch operation {
	case "stop":
		toasts = append(toasts, resources.Toast{Type: "info", Title: "Info", Text: "Gracefully stopping " + kind + ".<br/>It could take a while depending on the " + kind + "."})
	case "remove":
		toasts = append(toasts, resources.Toast{Type: "info", Title: "Info", Text: "Removing the " + kind + " container."})
	default:
		toasts = append(toasts, successToast(apiwrite.Title(operation)+" command queued."))
	}
	return actionAnswer(c, true, toasts...)
}

func saveWorkloadDNS(c *webauth.Context, node *models.Node, workloadUUID, name string) (*webauth.Response, error) {
	item, err := workloadOnNode(c, node, workloadUUID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, webauth.Missing("NodeWorkload")
	}
	field := "dnsNames." + item.UUID
	if strings.TrimSpace(name) == "" {
		return nil, webauth.Fail(field, "The internal DNS name field is required.")
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		_, err := workload.RenameDNS(u, item.ID, name)
		return err
	})
	if err != nil {
		var invalid *workload.Invalid
		if errors.As(err, &invalid) {
			return nil, webauth.Fail(field, invalid.Errors.First())
		}
		return nodeActionError(c, err)
	}
	return actionAnswer(c, true, successToast("Internal DNS name updated."))
}
