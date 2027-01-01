// Package clustermoves serves the Move to cluster card (components/resource/MoveToCluster.svelte)
// and its endpoints for v4 applications, databases, and services: the props, the check, the move,
// Move back, Stop forwarding, and the status poll of a running move.
package clustermoves

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clustermove"
	"app/internal/clustermovedata"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/workload"
	"app/models"
)

// Props is MoveToClusterController::props(): the props of the card, or nil when it does not show.
// It runs in the transaction that loaded the resource and reads the team of the resource, never
// the session team. The caller adds it to the props of Resource Operations as moveToCluster.
func Props(place *webplace.Place) (any, error) {
	if place == nil || place.Unit() == nil || place.Context() == nil {
		return nil, nil
	}
	u, c := place.Unit(), place.Context()
	enabled, err := clusternode.Enabled(u.Ctx)
	if err != nil {
		return nil, err
	}
	if !enabled || !clustermove.SupportsSource(place.Resource) {
		return nil, nil
	}
	allowed, err := place.Can("update")
	if err != nil || !allowed {
		return nil, err
	}
	latest, err := clustermove.LatestMove(u.Ctx, u, place.Resource)
	if err != nil {
		return nil, err
	}
	move, err := moveView(u, c, place.Resource, latest)
	if err != nil {
		return nil, err
	}
	clusters, err := clusterOptions(u, place.Team)
	if err != nil {
		return nil, err
	}
	environments, err := environmentOptions(u, place.Team)
	if err != nil {
		return nil, err
	}
	params := place.Parameters()
	url := func(name string) string {
		return c.Path("project."+place.Type+".resource-operations.cluster."+name, params...)
	}
	return inertia.P(
		"move", move,
		"environmentId", strconv.FormatInt(apiwrite.Int(place.Resource.Get("environment_id")), 10),
		"clusters", clusters,
		"environmentOptions", environments,
		"maxKeepDays", clustermove.MaxKeepDays,
		"urls", inertia.P(
			"check", url("check"),
			"move", url("move"),
			"moveBack", url("move-back"),
			"stopForwarding", url("stop-forwarding"),
			"status", c.Path("resource.cluster-move.status", "type", place.Type, "uuid", place.Resource.UUID()),
		),
	), nil
}

func clusterOptions(u *apiwrite.Unit, team int64) ([]inertia.Props, error) {
	clusters, err := models.ListOwned[models.NodeCluster](u.Ctx, team, "name", "true")
	if err != nil {
		return nil, err
	}
	out := make([]inertia.Props, 0, len(clusters))
	for _, cluster := range clusters {
		nodes, err := models.List[models.Node](u.Ctx, "name", "node_cluster_id=$1 AND role IN ('worker','controller-worker')", cluster.ID)
		if err != nil {
			return nil, err
		}
		options := []inertia.Props{inertia.P("value", "", "label", "Automatic placement")}
		for _, node := range nodes {
			options = append(options, inertia.P("value", strconv.FormatInt(node.ID, 10), "label", node.Name))
		}
		out = append(out, inertia.P("value", strconv.FormatInt(cluster.ID, 10), "label", cluster.Name, "nodes", options))
	}
	return out, nil
}

func environmentOptions(u *apiwrite.Unit, team int64) ([]inertia.Props, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT e.id,p.name,e.name FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1`, team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type option struct {
		id          int64
		project     string
		environment string
	}
	var list []option
	for rows.Next() {
		var item option
		if err := rows.Scan(&item.id, &item.project, &item.environment); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].project+"/"+list[i].environment < list[j].project+"/"+list[j].environment
	})
	out := make([]inertia.Props, 0, len(list))
	for _, item := range list {
		out = append(out, inertia.P("value", strconv.FormatInt(item.id, 10), "label", item.project+" / "+item.environment))
	}
	return out, nil
}

// moveView is MoveToClusterController::moveView(): what the card shows of the latest move.
func moveView(u *apiwrite.Unit, c *webauth.Context, source *apiwrite.Record, move *models.ClusterMove) (any, error) {
	if move == nil || (move.Status != clustermove.Running && move.Status != clustermove.Completed && move.Status != clustermove.Failed) {
		return nil, nil
	}
	var target any
	var stack *models.NodeStack
	var workloadRow *models.NodeWorkload
	var err error
	if move.NodeStackID != nil {
		stack, err = models.First[models.NodeStack](u.Ctx, "", "id=$1", *move.NodeStackID)
		if err != nil {
			return nil, err
		}
	}
	if move.NodeWorkloadID != nil {
		workloadRow, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *move.NodeWorkloadID)
		if err != nil {
			return nil, err
		}
	}
	if stack != nil {
		project, environment, err := targetLocation(u, stack.ProjectID, stack.EnvironmentID)
		if err != nil {
			return nil, err
		}
		url := c.Path("project.cluster-stack.show", "project_uuid", project, "environment_uuid", environment, "stack_uuid", stack.UUID)
		target = inertia.P("isStack", true, "name", stack.Name, "url", url)
	} else if workloadRow != nil {
		project, environment, err := targetLocation(u, workloadRow.ProjectID, workloadRow.EnvironmentID)
		if err != nil {
			return nil, err
		}
		url := c.Path("project.cluster-application.show", "project_uuid", project, "environment_uuid", environment, "workload_uuid", workloadRow.UUID)
		target = inertia.P("isStack", false, "name", workloadRow.Name, "url", url)
	}

	now := u.Now()
	deletesAt := clustermove.DeletesAt(move)
	var deletesOn, deletesIn any
	if deletesAt != nil {
		deletesOn = deletesAt.UTC().Format("2006-01-02")
		deletesIn = phptime.Ago(deletesAt.UTC(), now.UTC())
	}
	var forward any
	if clustermove.HasActiveForward(move) {
		after := "on ."
		if move.PurgeAfter != nil {
			if move.PurgeAfter.Before(now) {
				after = "within the next hour."
			} else {
				after = "on " + move.PurgeAfter.UTC().Format("2006-01-02") + "."
			}
		}
		forward = inertia.P("minimumHours", clustermovedata.MinimumHours, "deletesAfterStop", after)
	}
	missing, err := clustermove.MissingDNSForMove(u.Ctx, u, move)
	if err != nil {
		return nil, err
	}
	missingList := []inertia.Props{}
	for _, item := range missing {
		list := item.Missing
		if list == nil {
			list = []string{}
		}
		missingList = append(missingList, inertia.P("hostname", item.Hostname, "missing", list))
	}
	canMoveBack, err := clustermove.CanMoveBack(u.Ctx, u, move)
	if err != nil {
		return nil, err
	}
	step := ""
	if move.Step != nil {
		step = strings.ReplaceAll(*move.Step, "_", " ")
	}
	var failure any
	if move.Error != nil {
		failure = *move.Error
	}
	var logText any = ""
	if move.Log != nil {
		logText = *move.Log
	}
	lost := []string{}
	if move.LostSettings != nil {
		lost = toStrings(move.LostSettings.Decode())
	}
	return inertia.P(
		"id", move.ID,
		"status", move.Status,
		"step", step,
		"error", failure,
		"log", logText,
		"lostSettings", lost,
		"target", target,
		"deletesOn", deletesOn,
		"deletesIn", deletesIn,
		"forward", forward,
		"missingDns", missingList,
		"canMoveBack", canMoveBack,
	), nil
}

func targetLocation(u *apiwrite.Unit, projectID, environmentID *int64) (string, string, error) {
	if projectID == nil || environmentID == nil {
		return "", "", nil
	}
	var project, environment string
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1 AND p.id=$2`,
		*environmentID, *projectID).Scan(&project, &environment)
	if err != nil {
		return "", "", nil
	}
	return project, environment, nil
}

func toStrings(value any) []string {
	out := []string{}
	switch list := value.(type) {
	case []any:
		for _, item := range list {
			out = append(out, apiwrite.String(item))
		}
	case []string:
		out = append(out, list...)
	}
	return out
}

// Frame is the form of the card, in the transaction of a request.
type Frame struct {
	*webauth.Context
	Unit  *apiwrite.Unit
	Place *webplace.Place

	Cluster     *models.NodeCluster
	Environment *models.Environment
	Node        *models.Node
	formErr     error
}

func modelLabel(kind string) string {
	switch kind {
	case "application":
		return "Application"
	case "service":
		return "Service"
	}
	return "Database"
}

// loadResourceForm is form() without the selection: the resource of the route, with update access
// and availability.
func loadResourceForm(c *webauth.Context, u *apiwrite.Unit) (*Frame, error) {
	place, err := webplace.FromRoute(c, u)
	if err != nil {
		return nil, err
	}
	if err := place.Authorize("update"); err != nil {
		return nil, err
	}
	enabled, err := clusternode.Enabled(u.Ctx)
	if err != nil {
		return nil, err
	}
	if !enabled || !clustermove.SupportsSource(place.Resource) {
		return nil, webauth.Missing(modelLabel(place.Type))
	}
	return &Frame{Context: c, Unit: u, Place: place}, nil
}

// loadSelectionForm is form(): the resource and the submitted selection in the team of the resource.
func loadSelectionForm(c *webauth.Context, u *apiwrite.Unit) (*Frame, error) {
	f, err := loadResourceForm(c, u)
	if err != nil || f == nil {
		return f, err
	}
	if message := f.selectValues(c.Form()); message != "" {
		return f, &selectionError{message}
	}
	return f, nil
}

type selectionError struct{ message string }

func (e *selectionError) Error() string { return e.message }

func (f *Frame) selectValues(in apiwrite.Input) string {
	if errs := in.Validate(nil, apiwrite.F("clusterId", "nullable|string"), apiwrite.F("environmentId", "nullable|string"), apiwrite.F("nodeId", "nullable|string")); errs.Any() {
		return errs.First()
	}
	team := f.Place.Team
	clusterID := in.Text("clusterId")
	environmentID := in.Text("environmentId")
	nodeID := in.Text("nodeId")
	clusters, err := models.ListOwned[models.NodeCluster](f.Unit.Ctx, team, "name", "true")
	if err != nil {
		f.formErr = err
		return ""
	}
	for _, cluster := range clusters {
		if strconv.FormatInt(cluster.ID, 10) == clusterID {
			f.Cluster = cluster
			break
		}
	}
	if f.Cluster == nil {
		return "Select a cluster of the team."
	}
	environment, err := models.FirstOwned[models.Environment](f.Unit.Ctx, team, "", "id=$2", apiwrite.Int(environmentID))
	if err != nil {
		f.formErr = err
		return ""
	}
	if environment == nil {
		return "Select an environment of the team."
	}
	f.Environment = environment
	if strings.TrimSpace(nodeID) != "" {
		node, err := models.First[models.Node](f.Unit.Ctx, "", "id=$1 AND node_cluster_id=$2", apiwrite.Int(nodeID), f.Cluster.ID)
		if err != nil {
			f.formErr = err
			return ""
		}
		if node == nil {
			return "Select a server of the cluster."
		}
		f.Node = node
	}
	return ""
}

// formErr is a database failure during the selection; the caller returns it after the request.
func (f *Frame) Err() error { return f.formErr }

// action prepares the request in one transaction and leaves the loaded form for the action.
func action(fn func(*webauth.Context, *Frame) (bool, *webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var response *webauth.Response
		var userErr, selectionMsg string
		err := c.Write(func(u *apiwrite.Unit) error {
			f, err := loadSelectionForm(c, u)
			if err != nil {
				var selection *selectionError
				if errors.As(err, &selection) {
					selectionMsg = selection.message
					return nil
				}
				return err
			}
			if f.Err() != nil {
				return f.Err()
			}
			ok, got, err := fn(c, f)
			if err != nil {
				if text, translated := userMessage(err); translated {
					userErr = text
					return nil
				}
				return err
			}
			if ok {
				response = got
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if selectionMsg != "" {
			return c.JSON(200, append(emptyCheck([]string{selectionMsg}), inertia.Prop{Name: "toasts", Value: []inertia.Props{}}))
		}
		if userErr != "" {
			return toastError(c, userErr)
		}
		return response, nil
	}
}

func userMessage(err error) (string, bool) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return refusal.Message, true
	}
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return invalid.Error(), true
	}
	if reasons, ok := errors.AsType[*clustermove.Reasons](err); ok {
		return reasons.Error(), true
	}
	if invalid, ok := errors.AsType[*apiwrite.ValidationError](err); ok {
		return invalid.Message, true
	}
	return "", false
}

// shown gives the user a refusal or the error of a server. Any other error is a defect, whose text can have internal details.
func shown(c *webauth.Context, err error) (*webauth.Response, error) {
	if text, ok := userMessage(err); ok {
		return toastError(c, text)
	}
	if text, ok := webaction.Message(err); ok {
		return toastError(c, text)
	}
	return nil, err
}

func toast(c *webauth.Context, kind, title, text string) (*webauth.Response, error) {
	list := []inertia.Props{inertia.P("type", kind, "title", title, "description", text)}
	return c.JSON(200, inertia.P("toasts", list))
}

func toastError(c *webauth.Context, text string) (*webauth.Response, error) {
	return toast(c, "error", "Error", phpvalue.EscapeHTML(text))
}

func toastSuccess(c *webauth.Context, text string) (*webauth.Response, error) {
	return toast(c, "success", "Success", text)
}

func emptyCheck(reasons []string) inertia.Props {
	if reasons == nil {
		reasons = []string{}
	}
	return inertia.P(
		"check", inertia.P(
			"reasons", reasons,
			"lostSettings", []string{},
			"domainDns", []inertia.Props{},
			"manualDnsDomains", []string{},
			"ingressAddresses", []inertia.Props{},
			"hasAutomaticOff", false,
		),
	)
}

// Check is MoveToClusterController::check(): the reasons why the resource cannot move, or the DNS
// of its domains when it can.
var Check = action(func(c *webauth.Context, f *Frame) (bool, *webauth.Response, error) {
	actor := f.Place.Access
	requester := c.User.ID
	source := f.Place.Resource
	if err := clustermove.Authorize(f.Unit, source, f.Environment, f.Node, actor); err != nil {
		message := err.Error()
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			message = refusal.Message
		}
		response, err := c.JSON(200, append(emptyCheck([]string{message}), inertia.Prop{Name: "toasts", Value: []inertia.Props{}}))
		return true, response, err
	}
	reasons, err := clustermove.Check(c, f.Unit, source, f.Cluster, f.Node, actor, &requester)
	if err != nil {
		return false, nil, err
	}
	lost, err := clustermove.LostSettingsFor(c, f.Unit, source)
	if err != nil {
		return false, nil, err
	}
	dnsList := []inertia.Props{}
	manual := []string{}
	addresses := []inertia.Props{}
	hasOff := false
	if len(reasons) == 0 {
		domains, manualHosts, addrs, off, err := clustermove.DomainDNSFor(c, f.Unit, source, f.Cluster)
		if err != nil {
			return false, nil, err
		}
		for _, item := range domains {
			var provider any
			if item.Provider != nil {
				provider = *item.Provider
			}
			dnsList = append(dnsList, inertia.P("hostname", item.Hostname, "status", item.Status,
				"label", item.Label, "badgeType", item.BadgeType, "provider", provider))
		}
		manual = manualHosts
		hasOff = off
		for _, address := range addrs {
			addresses = append(addresses, inertia.P("type", recordType(address), "address", address))
		}
	}
	if reasons == nil {
		reasons = []string{}
	}
	if lost == nil {
		lost = []string{}
	}
	if manual == nil {
		manual = []string{}
	}
	data := inertia.P(
		"check", inertia.P(
			"reasons", reasons,
			"lostSettings", lost,
			"domainDns", dnsList,
			"manualDnsDomains", manual,
			"ingressAddresses", addresses,
			"hasAutomaticOff", hasOff,
		),
		"toasts", []inertia.Props{},
	)
	response, err := c.JSON(200, data)
	return true, response, err
})

func recordType(address string) string {
	if strings.Contains(address, ":") {
		return "AAAA"
	}
	return "A"
}

// Move is MoveToClusterController::move(): `reasons` when a check fails now.
func Move(c *webauth.Context) (*webauth.Response, error) {
	var acting *apiwrite.Service
	var source *apiwrite.Record
	var cluster *models.NodeCluster
	var environment *models.Environment
	var node *models.Node
	var actor clusternode.Actor
	var requester int64
	var selectionErr string
	var place *webplace.Place
	err := c.Write(func(u *apiwrite.Unit) error {
		f, err := loadSelectionForm(c, u)
		if err != nil {
			var selection *selectionError
			if errors.As(err, &selection) {
				selectionErr = selection.message
				return nil
			}
			return err
		}
		if f.Err() != nil {
			return f.Err()
		}
		acting = (&apiwrite.Call{Unit: u}).Acting()
		source, cluster, environment, node, actor, requester = f.Place.Resource, f.Cluster, f.Environment, f.Node, f.Place.Access, c.User.ID
		place = f.Place
		return nil
	})
	if err != nil {
		return nil, err
	}
	if selectionErr != "" {
		return sectionToasts(c, inertia.P("reasons", []string{selectionErr}))
	}
	if place == nil {
		return nil, webauth.Missing("Application")
	}
	_, err = clustermove.Move(c, acting, source, cluster, environment, node, actor, &requester)
	if err != nil {
		if reasons, ok := errors.AsType[*clustermove.Reasons](err); ok {
			return sectionToasts(c, inertia.P("reasons", reasons.Reasons))
		}
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			if refusal.Denied {
				return toastError(c, refusal.Message)
			}
			return sectionToasts(c, inertia.P("reasons", []string{refusal.Message}))
		}
		if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
			return sectionToasts(c, inertia.P("reasons", []string{invalid.Error()}))
		}
		return nil, err
	}
	return toastSuccess(c, "The move started.")
}

func sectionToasts(c *webauth.Context, data inertia.Props) (*webauth.Response, error) {
	return c.JSON(200, append(data, inertia.Prop{Name: "toasts", Value: []inertia.Props{}}))
}

// MoveBack is MoveToClusterController::moveBack().
func MoveBack(c *webauth.Context) (*webauth.Response, error) {
	var acting *apiwrite.Service
	var move *models.ClusterMove
	var actor clusternode.Actor
	var requester int64
	err := c.Write(func(u *apiwrite.Unit) error {
		f, err := loadResourceForm(c, u)
		if err != nil {
			return err
		}
		move, err = clustermove.LatestMove(u.Ctx, u, f.Place.Resource)
		if err != nil {
			return err
		}
		acting = (&apiwrite.Call{Unit: u}).Acting()
		actor = f.Place.Access
		requester = c.User.ID
		return nil
	})
	if err != nil {
		return nil, err
	}
	if move == nil {
		return toastError(c, "This resource has no move.")
	}
	if err := clustermove.MoveBack(c, acting, move, &requester, actor); err != nil {
		return shown(c, err)
	}
	return toastSuccess(c, "The v4 resource starts again.")
}

// StopForwarding is MoveToClusterController::stopForwarding().
func StopForwarding(c *webauth.Context) (*webauth.Response, error) {
	var acting *apiwrite.Service
	var move *models.ClusterMove
	err := c.Write(func(u *apiwrite.Unit) error {
		f, err := loadResourceForm(c, u)
		if err != nil {
			return err
		}
		move, err = clustermove.LatestMove(u.Ctx, u, f.Place.Resource)
		if err != nil {
			return err
		}
		acting = (&apiwrite.Call{Unit: u}).Acting()
		return nil
	})
	if err != nil {
		return nil, err
	}
	if move == nil || !clustermove.HasActiveForward(move) {
		return toastError(c, "The v4 proxy does not forward the domains of this resource.")
	}
	if err := clustermove.StopForwarding(c, acting, move, c.User.Name); err != nil {
		return shown(c, err)
	}
	return toastSuccess(c, "The v4 proxy no longer forwards the domains.")
}

// Status is MoveToClusterController::status(): the poll of a running move.
func Status(c *webauth.Context) (*webauth.Response, error) {
	var response *webauth.Response
	err := c.Write(func(u *apiwrite.Unit) error {
		place, err := webplace.FromUUID(c, u, c.Params["type"], c.Params["uuid"])
		if err != nil {
			return err
		}
		c.ActIn(u, place.Team)
		if err := place.Authorize("update"); err != nil {
			return err
		}
		enabled, err := clusternode.Enabled(u.Ctx)
		if err != nil {
			return err
		}
		if !enabled || !clustermove.SupportsSource(place.Resource) {
			return webauth.Missing(modelLabel(place.Type))
		}
		latest, err := clustermove.LatestMove(u.Ctx, u, place.Resource)
		if err != nil {
			return err
		}
		view, err := moveView(u, c, place.Resource, latest)
		if err != nil {
			return err
		}
		response, err = c.JSON(200, inertia.P("move", view))
		return err
	})
	return response, err
}
