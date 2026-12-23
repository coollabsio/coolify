package jobgit

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Input is one verified event with a resolved application. A nil file list
// means the provider could not return a complete response.
type webhookInput struct {
	Action         string   `json:"action"`
	Deployable     bool     `json:"deployable"`
	Title          string   `json:"title"`
	Message        string   `json:"message"`
	Commit         string   `json:"commit"`
	PR             int64    `json:"pull_request_id"`
	Fork           *bool    `json:"fork"`
	PublicPreviews bool     `json:"public_previews"`
	Watch          []string `json:"watch_paths"`
	Files          []string `json:"changed_files"`
}
type previewState struct {
	Exists  bool   `json:"exists"`
	Pending string `json:"pending_approval_commit"`
}

func webhook(in webhookInput, prior previewState, _ time.Time) (update, []effect, error) {
	if in.PR <= 0 {
		return nil, nil, errors.New("invalid pull request")
	}
	target := update{"pull_request_id": in.PR}
	switch in.Action {
	case "closed", "close":
		if prior.Exists {
			return update{"exists": false}, []effect{{"closed_update", target}, {"cleanup_preview", target}}, nil
		}
		return nil, nil, nil
	case "opened", "synchronize", "reopened":
		if !in.Deployable {
			return nil, nil, nil
		}
	default:
		return nil, nil, nil
	}
	if in.Fork == nil || in.Commit == "" {
		return nil, nil, errors.New("missing pull request origin or commit")
	}
	target["commit"] = in.Commit
	target["is_webhook"] = true
	target["git_type"] = "github"
	skip := func(reason string) (update, []effect, error) {
		target["status"] = "skipped"
		target["commit_message"] = "Skipped the preview deployment: " + reason
		return nil, []effect{{"skipped_deployment", target}}, nil
	}
	for _, msg := range []string{in.Title, in.Message} {
		msg = strings.ToLower(msg)
		if strings.Contains(msg, "[skip ci]") || strings.Contains(msg, "[skip cd]") {
			return skip("the pull request title or the head commit message contains a skip marker ([skip ci] or [skip cd]).")
		}
	}
	if *in.Fork && !in.PublicPreviews {
		return skip("the pull request comes from a fork and public PR deployments are disabled.")
	}
	if len(in.Watch) > 0 && in.Files != nil && !triggered(in.Watch, in.Files) {
		return skip("no changed file matches the watch paths.")
	}
	out := update{"exists": true, "is_same_repository": !*in.Fork, "is_fork_pull_request": *in.Fork}
	if prior.Pending != "" && prior.Pending != strings.ToLower(in.Commit) {
		out["pending_approval_commit"] = nil
	}
	var steps []effect
	if !prior.Exists {
		steps = append(steps, effect{"create_preview", update{"pull_request_id": in.PR, "git_type": "github"}})
	}
	// This only captures the queue request. Approval and execution remain
	// separate operations, and no webhook can grant its own approval.
	target["force_rebuild"] = false
	return out, append(steps, effect{"queue_application_deployment", target}), nil
}

type rule struct {
	pattern *regexp.Regexp
	exclude bool
}

// Application::matchPaths uses normalized watch paths. Last match wins.
// If all rules are negative, unmatched files are included by default.
func triggered(patterns, files []string) bool {
	var rules []rule
	onlyExclude := true
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		exclude := strings.HasPrefix(p, "!")
		onlyExclude = onlyExclude && exclude
		if p == "" {
			continue
		}
		re, err := glob(strings.TrimPrefix(p, "!"))
		if err == nil {
			rules = append(rules, rule{re, exclude})
		}
	}
	for _, file := range files {
		include := onlyExclude
		for _, r := range rules {
			if r.pattern.MatchString(file) {
				include = !r.exclude
			}
		}
		if include {
			return true
		}
	}
	return false
}

func glob(pattern string) (*regexp.Regexp, error) {
	var out strings.Builder
	out.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			if strings.HasPrefix(pattern[i:], "**") {
				i++
				if strings.HasPrefix(pattern[i+1:], "/") {
					i++
				}
				out.WriteString(".*")
			} else {
				out.WriteString("[^/]*")
			}
		case '?':
			out.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				out.WriteString(`\[`)
				continue
			}
			group := pattern[i+1 : i+1+end]
			out.WriteByte('[')
			if strings.HasPrefix(group, "!") || strings.HasPrefix(group, "^") {
				out.WriteByte('^')
				group = group[1:]
			}
			out.WriteString(regexp.QuoteMeta(group))
			out.WriteByte(']')
			i += end + 1
		default:
			out.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	return regexp.Compile(out.String() + "$")
}

type commentInput struct {
	Public            bool   `json:"public"`
	Status            string `json:"status"`
	Name              string `json:"name"`
	PR                int64  `json:"pull_request_id"`
	LogURL            string `json:"log_url"`
	ApplicationLogURL string `json:"application_log_url"`
	Preview           string `json:"preview_url"`
	Services          []struct {
		Name   string
		Domain string
	} `json:"services"`
	Scan           string `json:"scan"`
	CommentMissing bool   `json:"comment_missing"`
	CreatedID      int64  `json:"created_id"`
}
type commentState struct {
	ID int64 `json:"comment_id"`
}

func comment(in commentInput, prior commentState, now time.Time) (update, []effect, error) {
	if in.Public {
		return nil, nil, nil
	}
	if in.Status == "closed" {
		if prior.ID == 0 {
			return nil, nil, nil
		}
		return nil, []effect{{"delete_comment", update{"id": prior.ID}}}, nil
	}
	message := map[string]string{
		"queued": "is queued. ⏳", "in_progress": "is in progress. 🟡", "finished": "is ready. 🟢",
		"error": "failed. 🔴", "killed": "was killed. ⚫", "cancelled": "was cancelled. 🚫",
		"waiting_for_approval": "waits for approval. This pull request comes from a fork, so an admin must approve each commit in Coolify before it deploys. ✋",
	}[in.Status]
	if message == "" || now.IsZero() {
		return nil, nil, errors.New("invalid comment fixture")
	}
	body := fmt.Sprintf("The preview deployment for **%s** %s\n\n", in.Name, message)
	if in.Status == "finished" {
		if in.Services == nil && in.Preview != "" {
			body += "[Open Preview](" + in.Preview + ") | "
		}
		for _, svc := range in.Services {
			if url := strings.TrimSpace(strings.SplitN(svc.Domain, ",", 2)[0]); url != "" {
				body += "[Open " + svc.Name + "](" + url + ") | "
			}
		}
	}
	if in.Scan == "passed" || in.Scan == "blocked" {
		body += "Image scan: " + in.Scan + ". [Open in Coolify](" + in.LogURL + ")\n\n"
	}
	body += "[Open Build Logs](" + in.LogURL + ") | [Open Application Logs](" + in.ApplicationLogURL + ")\n\n\nLast updated at: " + now.UTC().Format(time.DateTime) + " CET"
	var steps []effect
	if prior.ID != 0 {
		steps = append(steps, effect{"update_comment", update{"id": prior.ID, "body": body}})
		if !in.CommentMissing {
			return nil, steps, nil
		}
	}
	if in.CreatedID <= 0 || in.PR <= 0 {
		return nil, nil, errors.New("missing synthetic comment response")
	}
	return update{"comment_id": in.CreatedID}, append(steps, effect{"create_comment", update{"pull_request_id": in.PR, "body": body}}), nil
}
