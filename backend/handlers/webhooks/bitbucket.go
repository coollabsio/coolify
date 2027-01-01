package webhooks

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/gitevents"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/models"
)

// BitbucketManual is Webhook\Bitbucket::manual(), for Bitbucket Cloud and Data Center.
var BitbucketManual = handle(bitbucketManual, failed)

var (
	cloudEvents = []string{"repo:push", "pullrequest:created", "pullrequest:updated", "pullrequest:rejected", "pullrequest:fulfilled"}
	// Data Center events and what they do.
	centerEvents = map[string]string{
		"repo:refs_changed": "push", "pr:opened": "deploy", "pr:from_ref_updated": "deploy", "pr:modified": "deploy",
		"pr:declined": "close", "pr:merged": "close", "pr:deleted": "close",
	}
)

type bitbucketBranch struct {
	name, commit string
	skip         bool
}

// bitbucketEvent is BitbucketWebhookContext.
type bitbucketEvent struct {
	action       string // push, deploy or close
	branch       string // Target branch of a pull request.
	sourceBranch string
	pushed       []bitbucketBranch
	request
}

func bitbucketManual(d *delivery) (*apiwrite.Response, error) {
	header := d.headerText("X-Event-Key")
	if apiwrite.Blank(header) {
		header = ""
	}
	key := phpvalue.ASCIILower(header)
	bodyKey := d.payload.get("eventKey")
	centerKey := key
	if key == "" && !apiwrite.Blank(bodyKey) {
		centerKey = phpvalue.ASCIILower(apiwrite.String(bodyKey))
	}
	_, handled := centerEvents[centerKey]
	isCenter := handled || strings.HasPrefix(centerKey, "pr:") || !apiwrite.Blank(bodyKey)
	if isCenter {
		key = centerKey
	} else {
		handled = slices.Contains(cloudEvents, key)
	}
	if !handled {
		return refuse(200, "Nothing to do. Event not handled.")
	}
	read, missing := readCloudEvent, "Nothing to do. No branch found in the request."
	if isCenter {
		read = readCenterEvent
		if key == "repo:refs_changed" {
			missing = "Nothing to do. Ref change is not a branch push update."
		}
	}
	event, err := read(d.payload, key)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return refuse(200, missing)
	}

	names := []string{}
	for _, identifier := range bitbucketRepositories(d.payload) {
		name := fullName(identifier)
		if apiwrite.Bool(name) && !slices.ContainsFunc(names, func(other string) bool {
			return gitevents.LooseEqual(phpvalue.ASCIILower(other), phpvalue.ASCIILower(name))
		}) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return refuse(200, "Nothing to do. Invalid repository.")
	}
	label := strings.Join(names, ", ")

	signature := d.headerText("X-Hub-Signature")
	algorithm, hash, wellFormed := strings.Cut(signature, "=")
	wellFormed = wellFormed && algorithm == "sha256"
	verify := func(secret string) bool { return wellFormed && equal(sign(d.body, secret), hash) }
	check := signedWith(verify)
	if !wellFormed {
		check = func(string) string { return "malformed_signature" }
	}
	branches, all := []string{event.branch}, []any{}
	for _, name := range names {
		all = append(all, name)
	}
	if event.action == "push" {
		branches = nil
		for _, pushed := range event.pushed {
			branches = append(branches, pushed.name)
			if err := d.beginConfigPush(nil, all, pushed.name, pushed.commit, verify); err != nil {
				return nil, err
			}
		}
		for _, name := range names {
			for _, pushed := range event.pushed {
				if err := d.startManualClusterBuilds("bitbucket", name, pushed.name, pushed.commit, pushed.skip, check); err != nil {
					return nil, err
				}
			}
		}
	} else {
		for _, name := range names {
			if err := d.startManualClusterPreviews(event.clusterPull(), name, check); err != nil {
				return nil, err
			}
		}
	}
	apps := []*models.Application{}
	for _, name := range names {
		where, args := "git_branch=ANY($1)", []any{branches}
		if event.action == "close" {
			where, args = "", nil
		}
		found, err := d.applications(name, where, args...)
		if err != nil {
			return nil, err
		}
		for _, app := range found {
			if !slices.ContainsFunc(apps, func(other *models.Application) bool { return other.ID == app.ID }) {
				apps = append(apps, app)
			}
		}
	}
	if len(apps) == 0 {
		return d.clusterOnlyManualResponse(d.attempt(signature))
	}
	for _, app := range apps {
		ok, err := d.checkSecret("bitbucket", app, apiwrite.M("repository", label, "event", key), check)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		t, err := d.target(app)
		if err != nil {
			return nil, err
		}
		switch {
		case !t.functional:
			d.reply("application", app.Name, "status", "failed", "message", "Server is not functional.")
		case event.action == "push":
			err = d.bitbucketPush(t, event, label)
		case event.action == "deploy":
			err = d.manualPreview(t, event.request, "PR title contains [skip cd] or [skip ci]. Skipping preview deployment.",
				"Preview deployment queued.", "Preview deployments disabled.")
		default:
			err = d.manualClose(app, event.ID)
		}
		if err != nil {
			return nil, err
		}
	}
	return d.manualReply(d.attempt(signature))
}

func (d *delivery) bitbucketPush(t *target, event *bitbucketEvent, label string) error {
	app := t.app
	reply := func(status, message string, more ...any) {
		d.reply(append([]any{"application", app.Name, "status", status, "message", message}, more...)...)
	}
	if !t.autoDeploy {
		reply("failed", "Auto deployment disabled.")
		return nil
	}
	pushed := event.pushed[slices.IndexFunc(event.pushed, func(b bitbucketBranch) bool { return b.name == app.GitBranch })]
	if pushed.skip {
		reply("skipped", "All commits contain [skip cd] or [skip ci]. Skipping deployment.", "application_uuid", app.UUID, "application_name", app.Name)
		return nil
	}
	uuid, result, err := d.deployNamed(app, pushed.commit)
	if err != nil {
		return err
	}
	if result.Status == deployqueue.StatusSkipped {
		reply("skipped", result.Message)
		return nil
	}
	reply("success", "Deployment queued.")
	return d.audited("bitbucket", "manual", app, uuid, pushed.commit, "repository", label)
}

// readCloudEvent is BitbucketCloudWebhookVariant::parse(). It is nil without a branch.
func readCloudEvent(p payload, key string) (*bitbucketEvent, error) {
	if key == "repo:push" {
		// Only a change of type "branch" is a branch: a tag can have the name of a branch but does not move it.
		return readPushedBranches(p, "push.changes", "new.name", "new.target.hash", func(change any) bool { return gitevents.Get(change, "new.type") == "branch" },
			func(change any) bool { return gitevents.SkipsDeploy(commitMessages(gitevents.Get(change, "commits"))) })
	}
	action := "deploy"
	if key == "pullrequest:rejected" || key == "pullrequest:fulfilled" {
		action = "close"
	}
	return readBitbucketRequest(p, action, bitbucketPaths{
		root: "pullrequest", branch: "destination.branch.name", from: "source.branch.name", commit: "source.commit.hash", url: "links.html.href",
		source: "source.repository.uuid", target: "destination.repository.uuid", webhook: "repository.uuid",
	})
}

// readCenterEvent is BitbucketDataCenterWebhookVariant::parse().
func readCenterEvent(p payload, key string) (*bitbucketEvent, error) {
	if centerEvents[key] == "push" {
		skip := gitevents.SkipsDeploy(commitMessages(p.get("commits")))
		return readPushedBranches(p, "changes", "ref.displayId", "toHash", func(change any) bool {
			kind := gitevents.Get(change, "type")
			return gitevents.Get(change, "ref.type") == "BRANCH" && (kind == "ADD" || kind == "UPDATE")
		}, func(any) bool { return skip })
	}
	return readBitbucketRequest(p, centerEvents[key], bitbucketPaths{
		root: "pullRequest", branch: "toRef.displayId", from: "fromRef.displayId", commit: "fromRef.latestCommit", url: "links.self.0.href",
		source: "fromRef.repository.id", target: "toRef.repository.id", webhook: "pullRequest.toRef.repository.id",
	})
}

func readPushedBranches(p payload, path, namePath, commitPath string, isBranch, skip func(change any) bool) (*bitbucketEvent, error) {
	event := &bitbucketEvent{action: "push"}
	for _, change := range gitevents.Entries(p.get(path)) {
		name := gitevents.Text(gitevents.Get(change.Value, namePath))
		if name == "" || !isBranch(change.Value) || slices.ContainsFunc(event.pushed, func(b bitbucketBranch) bool { return b.name == name }) {
			continue
		}
		commit, err := p.commit(path + "." + change.Key + "." + commitPath)
		if err != nil {
			return nil, err
		}
		event.pushed = append(event.pushed, bitbucketBranch{name, commit, skip(change.Value)})
	}
	if len(event.pushed) == 0 {
		return nil, nil
	}
	return event, nil
}

type bitbucketPaths struct{ root, branch, from, commit, url, source, target, webhook string }

func readBitbucketRequest(p payload, action string, at bitbucketPaths) (*bitbucketEvent, error) {
	in := func(path string) string { return at.root + "." + path }
	event := &bitbucketEvent{action: action, branch: gitevents.Text(p.get(in(at.branch))), sourceBranch: gitevents.Text(p.get(in(at.from)))}
	if event.branch == "" {
		return nil, nil
	}
	event.PullRequest = previews.PullRequest{Provider: "bitbucket"}
	var err error
	if event.Commit, err = p.commit(in(at.commit)); err != nil {
		return nil, err
	}
	title, err := p.str(in("title"), false)
	if err != nil {
		return nil, err
	}
	event.skip = gitevents.SkipsDeployAny(title)
	if event.ID, err = p.id(in("id"), true, maxDatabaseInteger); err != nil {
		return nil, err
	}
	if event.URL, err = p.url(in(at.url), false); err != nil {
		return nil, err
	}
	event.source, event.target, event.webhook = p.get(in(at.source)), p.get(in(at.target)), p.get(at.webhook)
	event.Fork = isFork(event.source, event.target)
	return event, nil
}

var cloneName = regexp.MustCompile(`[:/]([^/]+/[^/]+?)(?:\.git)?\n?$`)

// bitbucketRepositories is BitbucketRepositoryIdentifiers::fromPayload(). The
// payload is not signed yet, so at most 10 names are checked.
func bitbucketRepositories(p payload) []string {
	if name := gitevents.Text(p.get("repository.full_name")); name != "" {
		return []string{name}
	}
	var repository any
	for _, path := range []string{"repository", "pullRequest.toRef.repository", "pullRequest.fromRef.repository", "pullrequest.toRef.repository", "pullrequest.fromRef.repository"} {
		if repository = p.get(path); repository != nil {
			break
		}
	}
	names := []string{}
	if project, slug := gitevents.Text(gitevents.Get(repository, "project.key")), gitevents.Text(gitevents.Get(repository, "slug")); project != "" && slug != "" {
		names = append(names, project+"/"+slug)
	}
	for _, clone := range gitevents.Entries(gitevents.Get(repository, "links.clone")) {
		href := gitevents.Text(gitevents.Get(clone.Value, "href"))
		if href == "" {
			continue
		}
		if match := cloneName.FindStringSubmatch(href); match != nil {
			names = append(names, match[1])
		}
		parts, _ := phpvalue.ParseURL(href)
		path := strings.Trim(strings.ReplaceAll(strings.TrimSuffix(parts.Path, ".git"), ":", "/"), "/")
		if segments := strings.Split(path, "/"); len(segments) >= 2 {
			names = append(names, strings.Join(segments[len(segments)-2:], "/"))
		}
	}
	names = slices.DeleteFunc(gitevents.Unique(names), func(name string) bool { return !apiwrite.Bool(name) })
	return names[:min(len(names), 10)]
}
