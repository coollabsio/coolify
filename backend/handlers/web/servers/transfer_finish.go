package servers

import (
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/inertia"
	jobs "app/internal/jobs/servers"
	"app/internal/phptime"
	"app/internal/serversetup"
	"app/internal/webaction"
	"app/internal/webauth"
)

// The groups and texts of TransferFinishChecklist.
var (
	finishGroups     = []struct{ key, label string }{{"server", "Server"}, {"git", "Git and webhooks"}, {"dns", "Domains and DNS"}}
	finishGroupTypes = map[string][]string{
		"git": {"github_app_webhook", "github_app_urls", "gitlab_webhook", "manual_webhook", "git_source", "github_runners", "project_config"},
		"dns": {"dns_record", "domain"},
	}
	manualSteps  = []string{"github_app_urls", "previous_ssh_key"}
	stepFixes    = map[string]string{"github_app_webhook": "Set webhook URL", "sentinel": "Restart Sentinel", "dns_record": "Take ownership"}
	openStatuses = []string{"pending", "action", "unchecked"}
	ownPath      = regexp.MustCompile(`^/(?:[^/\\]|$)`)
)

// finishSteps gives transfer.finish and its items. finish is nil without a list.
func (s *Server) finishSteps() (finish *apiwrite.Map, items []*apiwrite.Map) {
	if s.Metadata == nil {
		return nil, nil
	}
	transfer, _ := s.Metadata.Get("transfer").(*apiwrite.Map)
	if transfer == nil {
		return nil, nil
	}
	if finish, _ = transfer.Get("finish").(*apiwrite.Map); finish == nil {
		return nil, nil
	}
	list, _ := finish.Get("items").([]any)
	for _, value := range list {
		if item, ok := value.(*apiwrite.Map); ok {
			items = append(items, item)
		}
	}
	return finish, items
}

// finishOpen is TransferFinishChecklist::isOpen().
func (s *Server) finishOpen() bool {
	finish, _ := s.finishSteps()
	return finish != nil && finish.Get("finished_at") == nil && !s.IsTransferredAway()
}

func stepOpen(item *apiwrite.Map) bool {
	return slices.Contains(openStatuses, apiwrite.String(item.Get("status")))
}

func stepGroup(kind string) string {
	for _, group := range []string{"git", "dns"} {
		if slices.Contains(finishGroupTypes[group], kind) {
			return group
		}
	}
	return "server"
}

// transferFinish is ServerTransferFinishController::data(): nil when the server has no open list.
func transferFinish(c *webauth.Context, s *Server) (any, error) {
	if !s.finishOpen() {
		return nil, nil
	}
	finish, items := s.finishSteps()
	done, open, groups := []inertia.Props{}, 0, map[string][]inertia.Props{}
	for _, item := range items {
		if !stepOpen(item) {
			done = append(done, inertia.P("key", apiwrite.String(item.Get("key")), "label", apiwrite.String(item.Get("label")), "message", item.Get("message")))
			continue
		}
		open++
		row, err := openStep(c, item)
		if err != nil {
			return nil, err
		}
		group := stepGroup(apiwrite.String(item.Get("type")))
		groups[group] = append(groups[group], row)
	}
	shown := []inertia.Props{}
	for _, group := range finishGroups {
		if len(groups[group.key]) > 0 {
			shown = append(shown, inertia.P("label", group.label, "items", groups[group.key]))
		}
	}
	var checked any
	if at := finish.Get("last_checked_at"); apiwrite.Bool(at) {
		checked = isoClock(at, "15:04")
	}
	link := func(route string) string { return c.Path("server.transfer-finish."+route, "server_uuid", s.UUID) }
	return inertia.P("teamId", s.TeamID, "openCount", open, "totalCount", len(items), "lastCheckedAt", checked, "openGroups", shown, "doneItems", done,
		"urls", inertia.P("refresh", link("refresh"), "checkAll", link("check-all"), "step", link("step"), "finish", link("finish"))), nil
}

// isoClock formats a saved time in the offset that it was saved with.
func isoClock(value any, layout string) string {
	at, ok := phptime.Parse(apiwrite.String(value))
	if !ok {
		return ""
	}
	return at.Format(layout)
}

func openStep(c *webauth.Context, item *apiwrite.Map) (inertia.Props, error) {
	kind := apiwrite.String(item.Get("type"))
	href, label, err := stepLink(c, kind, item)
	if err != nil {
		return nil, err
	}
	var link any
	if href != "" {
		link = inertia.P("href", href, "label", label, "external", strings.HasPrefix(href, "http"))
	}
	badge, tone := "Not checked yet", "neutral"
	switch item.Get("status") {
	case "action":
		badge, tone = "Needs action", "warning"
	case "unchecked":
		badge = "Cannot check"
	}
	details := []inertia.Props{}
	list, _ := item.Get("details").([]any)
	for _, value := range list {
		if detail, ok := value.(*apiwrite.Map); ok {
			details = append(details, inertia.P("label", apiwrite.String(detail.Get("label")), "value", apiwrite.String(detail.Get("value"))))
		}
	}
	return inertia.P("key", apiwrite.String(item.Get("key")), "label", apiwrite.String(item.Get("label")), "message", item.Get("message"), "hint", item.Get("hint"),
		"error", item.Get("error"), "details", details, "badgeLabel", badge, "badgeType", tone, "fixLabel", optional(stepFixes[kind]),
		"manualOnly", slices.Contains(manualSteps, kind), "link", link), nil
}

// stepLink is TransferFinishChecklist::linkOf(). An empty href is no link.
func stepLink(c *webauth.Context, kind string, item *apiwrite.Map) (href string, label any, err error) {
	if kind == "github_app_webhook" || kind == "github_app_urls" {
		var name, page, organization string
		err := c.App.DB.QueryRowContext(c, `SELECT name,COALESCE(html_url,''),COALESCE(organization,'') FROM github_apps WHERE uuid=$1 ORDER BY id LIMIT 1`,
			apiwrite.String(item.Get("subject"))).Scan(&name, &page, &organization)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, nil
		}
		if err != nil {
			return "", nil, err
		}
		// The html_url of a GitHub App comes from the bundle of another instance, so only web links are shown.
		address := gitsource.SettingsURL(page, organization, name)
		if scheme, _, _ := strings.Cut(strings.ToLower(address), ":"); scheme != "http" && scheme != "https" {
			return "", nil, nil
		}
		return address, "Open on GitHub", nil
	}
	saved, _ := item.Get("link").(string)
	if !ownPath.MatchString(saved) {
		return "", nil, nil
	}
	if label = item.Get("link_label"); label == nil {
		label = "Open"
	}
	return saved, label, nil
}

// answerFinish answers with the list as it is now.
func answerFinish(c *webauth.Context, s *Server, shown ...toast) (*webauth.Response, error) {
	fresh, err := s.reload(c)
	if err != nil {
		return nil, err
	}
	list, err := transferFinish(c, fresh)
	if err != nil {
		return nil, err
	}
	return toasts(c, inertia.P("transferFinish", list), shown...)
}

func queueStepChecks(c *webauth.Context, s *Server) error {
	return c.Write(func(u *apiwrite.Unit) error {
		u.Dispatch(handoff.Job{Class: `App\Jobs\CheckTransferFinishStepsJob`, Args: modelArgs(s.ID)})
		return nil
	})
}

// recheckAfter is TransferFinishChecklist::RECHECK_AFTER_SECONDS.
const recheckAfter = 30 * time.Second

// FinishRefresh is ServerTransferFinishController::refresh(). Every member of the team can see the list.
func FinishRefresh(c *webauth.Context) (*webauth.Response, error) {
	s, err := FindOwn(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	finish, items := s.finishSteps()
	if s.Admin(c) && s.finishOpen() && slices.ContainsFunc(items, stepOpen) {
		last, _ := finish.Get("last_checked_at").(string)
		at, ok := phptime.Parse(last)
		if last == "" || !ok || !at.After(c.App.Now().Add(-recheckAfter)) {
			if err := queueStepChecks(c, s); err != nil {
				return nil, err
			}
		}
	}
	return answerFinish(c, s)
}

// FinishCheckAll is ServerTransferFinishController::checkAll().
var FinishCheckAll = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	if err := s.throttleValidation(c); err != nil {
		return s.finishFailure(c, err)
	}
	if err := queueStepChecks(c, s); err != nil {
		return nil, err
	}
	return answerFinish(c, s)
})

func (s *Server) finishFailure(c *webauth.Context, err error) (*webauth.Response, error) {
	shown, err := errorToast(err)
	if err != nil {
		return nil, err
	}
	return answerFinish(c, s, shown)
}

// FinishStep is ServerTransferFinishController::step().
var FinishStep = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("action", "required", "in:check,fix,done"), apiwrite.F("key", "required", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	action, key := in.Text("action"), in.Text("key")
	if action == "check" && strings.HasPrefix(key, "server_connection:") {
		if err := s.throttleValidation(c); err != nil {
			return s.finishFailure(c, err)
		}
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	status, message, err := jobs.ChangeStep(c, dependencies(c), env, s.Server, key, action, c.User.Name)
	if err != nil {
		return s.finishFailure(c, err)
	}
	if action != "fix" {
		return answerFinish(c, s)
	}
	kind := "error"
	switch status {
	case "ok":
		kind = "success"
	case "pending":
		kind = "info"
	}
	return answerFinish(c, s, toast{kind: kind, html: serversetup.EscapeHTML(message)})
})

// FinishClose is ServerTransferFinishController::finish().
var FinishClose = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	_, items := s.finishSteps()
	skipped := 0
	for _, item := range items {
		if stepOpen(item) {
			skipped++
		}
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	if err := jobs.FinishTransfer(c, dependencies(c), env, s.Server, c.User.ID); err != nil {
		return s.finishFailure(c, err)
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		return u.Audit("ui.server.transfer_finished", apiwrite.M("team_id", s.TeamID, "server_uuid", s.UUID, "skipped_steps", skipped))
	})
	if err != nil {
		return nil, err
	}
	return answerFinish(c, s, toast{kind: "success", html: "The transfer is finished."})
})
