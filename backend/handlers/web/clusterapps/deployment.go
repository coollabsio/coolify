package clusterapps

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/models"
)

// deployment is the log of one deployment.
func (p *page) deployment(operation *models.NodeOperation) (inertia.Props, error) {
	node, err := models.First[models.Node](p.unit.Ctx, "", "id=$1", operation.NodeID)
	if err != nil {
		return nil, err
	}
	var revision *models.NodeWorkloadRevision
	if operation.NodeWorkloadRevisionID != nil {
		if revision, err = models.First[models.NodeWorkloadRevision](p.unit.Ctx, "", "id=$1", *operation.NodeWorkloadRevisionID); err != nil {
			return nil, err
		}
	}
	server := "the server"
	if node != nil {
		server = node.Name
	}
	build, err := p.buildOf(revision)
	if err != nil {
		return nil, err
	}
	var step any
	if build != nil {
		if step, err = p.buildStep(build, false); err != nil {
			return nil, err
		}
	}
	label, badge := statusTexts(operation.Status)
	return inertia.P("uuid", operation.UUID, "build", step, "status", label, "deployStatus", label, "statusType", badge, "isActive", active(operation.Status),
		"duration", p.took(operation), "deployStarted", true, "deployOpen", true, "deployNote", nil, "lines", logLines(operation, revision, build, server)), nil
}

func logLine(at time.Time, text string, wrong bool) inertia.Props {
	return inertia.P("timestamp", at.UTC().Format("2006-Jan-02 15:04:05"), "line", text, "stderr", wrong)
}

func logLines(operation *models.NodeOperation, revision *models.NodeWorkloadRevision, build *models.NodeBuild, server string) []inertia.Props {
	lines := []inertia.Props{}
	add := func(at time.Time, text string, wrong bool) {
		lines = append(lines, logLine(at, text, wrong))
	}
	created, updated := moment(operation.CreatedAt), moment(operation.UpdatedAt)
	add(created, "Deployment queued.", false)
	if revision != nil {
		add(created, fmt.Sprintf("Revision %s uses image %s.", revision.UUID, phpvalue.OrEmpty(revision.Image)), false)
		switch {
		case build == nil:
		case !nodebuild.UsesGit(build.SourceType):
			add(created, "The image was built from the Dockerfile of the application.", false)
		case phpvalue.OrEmpty(build.CommitSha) != "":
			add(created, fmt.Sprintf("The image was built from commit %s of branch %s.", *build.CommitSha, phpvalue.OrEmpty(build.GitBranch)), false)
		default:
			add(created, fmt.Sprintf("The image was built from branch %s.", phpvalue.OrEmpty(build.GitBranch)), false)
		}
	}
	request, _ := operation.Request.Decode().(*apiwrite.Map)
	switch apiwrite.String(request.Get("pull_policy")) {
	case "":
	case "newer":
		add(created, "The image is pulled when a newer version exists.", false)
	default:
		add(created, "The image is pulled only when it is missing on the server.", false)
	}
	if operation.DispatchedAt != nil {
		attempt := ""
		if operation.AttemptCount > 1 {
			attempt = fmt.Sprintf(" (attempt %d)", operation.AttemptCount)
		}
		add(*operation.DispatchedAt, "Sent the deployment to "+server+attempt+".", false)
	}
	if operation.StartedAt != nil {
		add(*operation.StartedAt, "Deployment started.", false)
	}

	result, _ := operation.Result.Decode().(*apiwrite.Map)
	events, _ := result.Get("sentinel_events").([]any)
	previous := ""
	for _, item := range events {
		event, _ := item.(*apiwrite.Map)
		status := apiwrite.String(event.Get("status"))
		text := eventText(status, strings.TrimSpace(apiwrite.String(event.Get("reason"))))
		if text == "" || text == previous {
			continue
		}
		previous = text
		at, ok := phptime.Parse(apiwrite.String(event.Get("at")))
		if !ok {
			at = updated
		}
		add(at, text, status == "failed")
	}

	finished := updated
	if operation.CompletedAt != nil {
		finished = *operation.CompletedAt
	}
	switch operation.Status {
	case clusternode.Succeeded:
		add(finished, "Deployment finished successfully.", false)
	case clusternode.Failed:
		add(finished, "Deployment failed.", true)
	case clusternode.TimedOut:
		add(finished, "The server did not report a result in time.", true)
	case clusternode.Uncertain:
		add(finished, "The result is uncertain. Coolify checks it again when the server answers.", true)
	case clusternode.Cancelled:
		add(finished, "Deployment cancelled.", false)
	}
	for line := range strings.FieldsFuncSeq(phpvalue.OrEmpty(operation.Error), func(r rune) bool { return r == '\n' || r == '\r' }) {
		add(finished, line, true)
	}
	return lines
}

// The texts of Sentinel in plain words. An empty text repeats what the line before it said.
var eventTexts = map[string]string{
	"Sentinel deploys the revision.":                                         "Deploying the new version.",
	"Sentinel started the new container and waits until it is healthy.":      "Started the new container. Waiting until it is ready.",
	"Sentinel waits until the new container is healthy.":                     "",
	"Sentinel started the container.":                                        "Started the container.",
	"Sentinel started the container again, and it runs.":                     "Started the container again. It is running.",
	"Sentinel waits for Coolify before it deploys the revision.":             "Waiting for Coolify before the deployment starts.",
	"Sentinel waits for Coolify to send the revision again.":                 "Waiting for Coolify to send the deployment again.",
	"The container stopped again. Sentinel starts it again after a backoff.": "The container stopped again. It starts again after a short wait.",
	"The container stopped. Sentinel started it again.":                      "The container stopped and was started again.",
}

var (
	waitsForNetwork = regexp.MustCompile(`^Sentinel waits for network revision \d+\.$`)
	subject         = regexp.MustCompile(`^Sentinel (\w)`)
)

func eventText(status, reason string) string {
	text, known := eventTexts[reason]
	switch {
	case known:
	case waitsForNetwork.MatchString(reason):
		text = "Waiting for the cluster network to update."
	default:
		text = subject.ReplaceAllStringFunc(reason, func(match string) string { return strings.ToUpper(match[len(match)-1:]) })
	}
	outcome := ""
	switch status {
	case "healthy":
		outcome = "The container is running."
	case "failed":
		outcome = "The deployment failed."
	case "stopped":
		outcome = "The container is stopped."
	case "removed":
		outcome = "The containers are removed."
	default:
		if reason == "" {
			return "Deployment in progress."
		}
		return text
	}
	if text == "" || text == outcome {
		return outcome
	}
	return outcome + " " + text
}
