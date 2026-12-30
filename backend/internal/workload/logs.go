package workload

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/containerlogs"
	"app/internal/nodelink"
	"app/internal/phptime"
	"app/internal/remote"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	maxLogLines = 10000 // The limit of Sentinel.
	logTime     = 15 * time.Second
)

var (
	colors     = regexp.MustCompile(`\x1B(?:[@-Z\\-_]|\[[0-?]*[ -/]*[@-~])`)
	lineTime   = regexp.MustCompile(`(?m)^\d{4}-\d{2}-\d{2}T\S+ `)
	plainValue = regexp.MustCompile(`^(?:-?\d+(?:\.\d+)?|true|false|null|yes|no|on|off|production|development|staging|localhost)$`)
)

type LogOptions struct {
	Lines      int64  // 1000 when 0, and at most 10000. -1 is as many as possible.
	Since      string // Only lines from this RFC 3339 time on.
	Timestamps bool
	Export     bool // A copy, a download or an API answer: more text, and always without secrets.
	Redact     bool // Hide the secrets of the application in the viewer too.
}

// Logs are the last lines of a container of the workload. container is the UUID of its node_containers row.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Write, because logs
// can have secrets. Errors for the user are a *Refusal.
func Logs(ctx context.Context, s *apiwrite.Service, link nodelink.Link, workloadID int64, container string, o LogOptions) (string, error) {
	request := &controlv1.ContainerLogsRequest{Lines: uint32(logLines(o.Lines))}
	if o.Since != "" {
		at, ok := phptime.Parse(o.Since)
		if !ok || at.Unix() <= 0 {
			return "", refuse("The start time of the logs is not valid.")
		}
		seconds := at.Unix()
		request.SinceUnixSeconds, request.Lines = &seconds, maxLogLines
	}
	var node *models.Node
	var locked []string
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil {
			return err
		}
		row, err := models.First[models.NodeContainer](u.Ctx, "", "uuid=$1 AND node_workload_id=$2 AND is_managed AND node_id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$2)", container, workloadID)
		if err != nil {
			return err
		}
		if workload == nil || row == nil {
			return refuse("The container no longer exists. Refresh the page.")
		}
		request.Name = row.Name
		if node, err = models.FirstOwned[models.Node](u.Ctx, workload.TeamID, "", "id=$2", row.NodeID); err != nil {
			return err
		}
		if node == nil {
			return refuse("The application is not placed on this server.")
		}
		if o.Export || o.Redact {
			locked, err = logSecrets(u, workload)
		}
		return err
	})
	if err != nil {
		return "", err
	}
	if supported, known := clusternode.Supports(node, logsCapability); known && !supported {
		return "", refuse("Upgrade Sentinel on this server to view logs.")
	}
	if !node.IsReachable {
		return "", refuse("Sentinel on this server is not connected.")
	}

	ctx, cancel := context.WithTimeout(ctx, logTime)
	defer cancel()
	result, err := nodelink.Send(ctx, link, node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilityContainerLogs, Payload: &controlv1.Command_ContainerLogs{ContainerLogs: request},
	})
	var failure *nodelink.Failure
	switch {
	case offline(err):
		return "", refuse("Sentinel on this server is not connected.")
	case errors.Is(err, nodelink.ErrUnsupported):
		return "", refuse("Upgrade Sentinel on this server to view logs.")
	case errors.As(err, &failure):
		return "", refuse("Sentinel could not read the logs: %s", clusternode.Limit(remote.Redact(failure.Message, nil, nil), 500))
	case err != nil:
		return "", err
	}
	answer := result.GetContainerLogs()
	if answer == nil {
		return "", errors.New("Sentinel sent no logs")
	}
	return shownLogs(answer, o, locked), nil
}

func logLines(lines int64) int64 {
	switch {
	case lines == -1:
		return maxLogLines
	case lines <= 0:
		return 1000
	}
	return min(lines, maxLogLines)
}

func shownLogs(answer *controlv1.ContainerLogsResult, o LogOptions, locked []string) string {
	limit := containerlogs.MaxDisplay
	if o.Export {
		limit = containerlogs.MaxDownload
	}
	logs := remote.SanitizeUTF8(colors.ReplaceAllString(answer.Logs, ""))
	cut := len(logs) > limit
	if cut {
		logs = logs[:limit]
	}
	if !o.Timestamps {
		logs = lineTime.ReplaceAllString(logs, "") // First, because a secret can have more than one line.
	}
	if o.Export || o.Redact {
		logs = remote.Redact(logs, nil, locked)
	}
	logs = strings.TrimRight(remote.SanitizeUTF8(logs), "\n")
	if answer.Truncated {
		logs += "\n\n[... Output truncated by Sentinel ...]"
	}
	if cut {
		logs += "\n\n[... Output truncated at " + strconv.Itoa(limit/1024/1024) + "MB limit ...]"
	}
	return logs
}

// logSecrets are the values that logs must not show: secret files, locked variables and variables that come from a shared one. With
// the setting of the application they are all variables. The running container can have an older revision than the latest one.
func logSecrets(u *apiwrite.Unit, workload *models.NodeWorkload) ([]string, error) {
	revisions, err := models.List[models.NodeWorkloadRevision](u.Ctx, "id DESC", "node_workload_id=$1 AND (id=(SELECT max(id) FROM node_workload_revisions WHERE node_workload_id=$1) OR "+
		"id IN (SELECT node_workload_revision_id FROM node_containers WHERE node_workload_id=$1))", workload.ID)
	if err != nil {
		return nil, err
	}
	variables, err := models.List[models.EnvironmentVariable](u.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2 AND NOT is_preview", workloadClass, workload.ID)
	if err != nil {
		return nil, err
	}
	hidden := map[string]bool{}
	for _, variable := range variables {
		raw, err := variable.Value.Open(u.Crypt)
		if err != nil {
			return nil, err
		}
		if variable.IsShownOnce || strings.Contains(raw, "{{") {
			hidden[variable.Key] = true
		}
	}
	var values []string
	add := func(value string) {
		if value != "" && !plainValue.MatchString(strings.ToLower(value)) {
			values = append(values, value)
		}
	}
	for _, revision := range revisions {
		secrets, err := openMap(u.Crypt, revision.Secrets)
		if err != nil {
			return nil, err
		}
		for _, name := range secrets.Keys() {
			if entry, ok := secrets.Get(name).(*apiwrite.Map); ok {
				add(apiwrite.String(entry.Get("value")))
			} else {
				add(apiwrite.String(secrets.Get(name)))
			}
		}
		environment, err := openMap(u.Crypt, revision.Environment)
		if err != nil {
			return nil, err
		}
		for _, name := range environment.Keys() {
			if !strings.HasPrefix(name, "COOLIFY_") && (workload.RedactAllEnvValuesInLogs || hidden[name]) {
				add(apiwrite.String(environment.Get(name)))
			}
		}
	}
	return values, nil
}
