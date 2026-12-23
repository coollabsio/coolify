package jobgit

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/text/width"
)

// Repository and URLs are pre-resolved from the fixture's application.
type deploymentInput struct {
	Repository     string `json:"repository"`
	Public         bool   `json:"public"`
	Permission     string `json:"deployments"`
	Deactivate     bool   `json:"deactivate"`
	Status         string `json:"status"`
	Started        bool   `json:"started"`
	Name           string `json:"name"`
	Commit         string `json:"commit"`
	Branch         string `json:"branch"`
	PR             int64  `json:"pull_request_id"`
	HeadRepository string `json:"head_repository"`
	HeadRef        string `json:"head_ref"`
	HeadSHA        string `json:"head_sha"`
	LogURL         string `json:"log_url"`
	Domains        string `json:"domains"`
	CreatedID      int64  `json:"created_id"`
	StatusError    bool   `json:"status_error"`
}
type deploymentState struct {
	ID    int64  `json:"github_deployment_id"`
	State string `json:"github_deployment_state"`
}

func (in deploymentInput) ref() string {
	commit := in.Commit
	if commit == "HEAD" || strings.TrimSpace(commit) == "" {
		commit = ""
	}
	if in.PR != 0 {
		if strings.TrimSpace(in.HeadRef) != "" && strings.EqualFold(in.HeadRepository, in.Repository) && (commit == "" || strings.EqualFold(in.HeadSHA, commit)) {
			return in.HeadRef
		}
		if commit == "" {
			return in.HeadSHA
		}
	}
	if commit != "" {
		return commit
	}
	return in.Branch
}

// GitHub environments use Str::limit($name, 255, ”). Laravel counts wide
// characters twice, and trims trailing whitespace only after truncation.
func environmentName(name string) string {
	cells := 0
	for i, r := range name {
		cells++
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			cells++
		}
		if cells > 255 {
			return strings.TrimRight(name[:i], " \t\n\r\x00\v")
		}
	}
	return name
}

func syncDeployment(in deploymentInput, prior deploymentState, _ time.Time) (update, []effect, error) {
	if in.Public || in.Permission != "write" || prior.State == "inactive" {
		return nil, nil, nil
	}
	state := map[string]string{"in_progress": "in_progress", "finished": "success", "failed": "failure", "cancelled-by-user": "error"}[in.Status]
	if in.Deactivate {
		state = "inactive"
	}
	if state == "" || state == prior.State {
		return nil, nil, nil
	}
	id := prior.ID
	changes := update{"github_deployment_state": state}
	var steps []effect
	if id == 0 {
		if state == "inactive" {
			return changes, nil, nil
		}
		if state == "error" || state == "failure" && !in.Started {
			return nil, nil, nil
		}
		ref := in.ref()
		if in.CreatedID <= 0 || ref == "" {
			return nil, nil, errors.New("missing synthetic github deployment response or ref")
		}
		id = in.CreatedID
		changes["github_deployment_id"] = id
		name, description := in.Name, "Coolify deployment"
		if in.PR != 0 {
			name += " (preview)"
			description = fmt.Sprintf("Coolify preview for PR #%d", in.PR)
		}
		steps = append(steps, effect{"create_deployment", update{
			"ref": ref, "environment": environmentName(name), "description": description,
			"auto_merge": false, "required_contexts": []string{}, "transient_environment": in.PR != 0, "production_environment": in.PR == 0,
		}})
	}
	if in.StatusError {
		return nil, nil, errors.New("synthetic github status request failed")
	}
	descriptions := map[string]string{
		"in_progress": "Deploying with Coolify.",
		"success":     "Deployed with Coolify.",
		"failure":     "The Coolify deployment failed.",
		"error":       "The Coolify deployment was cancelled.",
		"inactive":    "The pull request was closed.",
	}
	status := update{"state": state, "description": descriptions[state], "log_url": in.LogURL}
	url := strings.TrimSpace(strings.SplitN(in.Domains, ",", 2)[0])
	if state == "success" && (strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) {
		status["environment_url"] = url
	}
	steps = append(steps, effect{"deployment_status", update{"id": id, "data": status}})
	return changes, steps, nil
}
