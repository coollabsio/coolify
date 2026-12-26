package webhooks

import (
	"regexp"
	"slices"

	"app/internal/apiwrite"
	"app/internal/gitevents"
	"app/internal/handoff"
)

// configPush is ConfigPushRouter: it sends a push to the environments that
// follow its branch with coolify.json. Deployments of their managed applications
// wait until the file of the push is applied.
type configPush struct {
	pending    []*configEntry
	candidates []*configEntry // Links of a manual push that match it but not its signature.
}

type configEntry struct {
	link   *apiwrite.Record
	commit any
	held   []any
}

// gitSource names the app that signed a push.
type gitSource struct {
	class string
	id    int64
}

// beginConfigPush is beginConfigPush() for the names of one repository. source
// is nil for a manual webhook; verify then checks the secret of a link.
func (d *delivery) beginConfigPush(source *gitSource, names []any, branch, commit string, verify func(secret string) bool) error {
	valid := []string{}
	for _, name := range names {
		if name := fullName(name); name != "" {
			valid = append(valid, name)
		}
	}
	if len(valid) == 0 || apiwrite.Blank(branch) {
		return nil
	}
	matches := func(repository any) bool {
		return slices.ContainsFunc(valid, func(name string) bool { return repositoryMatches(repository, name) })
	}
	links, err := d.List("environment_config_link", "id", "mode='git' AND branch=$1", branch)
	if err != nil {
		return err
	}
	for _, link := range links {
		if !matches(link.Get("repository")) {
			continue
		}
		e := &configEntry{link: link, commit: nullable(commit)}
		if source != nil {
			if link.Raw("source_type") != source.class || apiwrite.Int(link.Raw("source_id")) != source.id {
				continue
			}
		} else if secret := link.Text("webhook_secret"); apiwrite.Blank(secret) || !verify(secret) {
			// The push can still have the signature of a managed application (see wait).
			d.push.candidates = append(d.push.candidates, e)
			continue
		}
		if err := d.addPending(e); err != nil {
			return err
		}
		if source != nil {
			continue
		}
		// One repository webhook signs with one secret, so the managed applications of the repository wait for this push.
		managed, err := d.List("application", "id", "environment_id=$1 AND config_key IS NOT NULL AND git_branch=$2", link.Raw("environment_id"), branch)
		if err != nil {
			return err
		}
		for _, app := range managed {
			if matches(app.Get("git_repository")) {
				e.held = append(e.held, app.UUID())
			}
		}
		if err := d.saveHeld(e); err != nil {
			return err
		}
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (d *delivery) addPending(e *configEntry) error {
	// An earlier push whose plan did not start yet keeps its held deployments.
	if e.link.Raw("pending_pushed_at") != nil {
		for _, held := range gitevents.Entries(e.link.Get("pending_held_deployments")) {
			e.held = append(e.held, held.Value)
		}
	}
	err := e.link.Fill(apiwrite.M("pending_commit_sha", e.commit, "pending_held_deployments", append([]any{}, e.held...), "pending_pushed_at", d.Now()))
	if err != nil {
		return err
	}
	d.push.pending = append(d.push.pending, e)
	d.push.candidates = slices.DeleteFunc(d.push.candidates, func(other *configEntry) bool { return other.link.ID() == e.link.ID() })
	return d.Save(e.link)
}

func (e *configEntry) uniqueHeld() []any {
	out := []any{}
	for _, uuid := range e.held {
		if !slices.Contains(out, uuid) {
			out = append(out, uuid)
		}
	}
	return out
}

func (d *delivery) saveHeld(e *configEntry) error {
	if err := e.link.Set("pending_held_deployments", e.uniqueHeld()); err != nil {
		return err
	}
	return d.Save(e.link)
}

// wait is ConfigPushRouter::hold(). The webhook verified the signature of this
// managed application, so the push is authentic for its environment too.
func (d *delivery) wait(_ *apiwrite.Unit, app *apiwrite.Record) (bool, error) {
	environment := apiwrite.Int(app.Raw("environment_id"))
	if app.Raw("config_key") == nil {
		return false, nil
	}
	for _, e := range slices.Clone(d.push.candidates) {
		if apiwrite.Int(e.link.Raw("environment_id")) == environment && e.link.Raw("suspended_at") == nil {
			if err := d.addPending(e); err != nil {
				return false, err
			}
		}
	}
	for _, e := range d.push.pending {
		if apiwrite.Int(e.link.Raw("environment_id")) != environment {
			continue
		}
		if e.link.Raw("suspended_at") != nil {
			return false, nil
		}
		e.held = append(e.held, app.UUID())
		return true, d.saveHeld(e)
	}
	return false, nil
}

// flush plans each link of the push with the applications that wait for it.
func (d *delivery) flush() error {
	pending := d.push.pending
	d.push.pending = nil
	for _, e := range pending {
		if err := e.link.Set("pending_pushed_at", nil); err != nil {
			return err
		}
		if err := d.Save(e.link); err != nil {
			return err
		}
		d.Dispatch(handoff.Job{Class: `App\Jobs\PlanEnvironmentConfigJob`, Args: handoff.Args{
			"link": handoff.Model("EnvironmentConfigLink", e.link.ID()), "trigger": "push", "commit": e.commit, "heldApplicationUuids": e.uniqueHeld(),
		}})
	}
	return nil
}

var fullCommit = regexp.MustCompile(`(?i)^[0-9a-f]{40}$`)

// commentConfigPlans plans coolify.json of a pull request from the same
// repository for each environment that follows its base branch.
func (d *delivery) commentConfigPlans(source int64, name, base string, pullRequest int64, commit string) error {
	if !fullCommit.MatchString(commit) {
		return nil
	}
	links, err := d.List("environment_config_link", "id", "mode='git' AND branch=$1 AND source_type=$2 AND source_id=$3 AND suspended_at IS NULL", base, githubApp, source)
	if err != nil {
		return err
	}
	for _, link := range links {
		if repositoryMatches(link.Get("repository"), name) {
			d.Dispatch(handoff.Job{Class: `App\Jobs\CommentConfigPlanJob`, Args: handoff.Args{
				"link": handoff.Model("EnvironmentConfigLink", link.ID()), "pullRequestId": pullRequest, "headSha": commit,
			}})
		}
	}
	return nil
}
