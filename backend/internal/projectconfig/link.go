// Package projectconfig plans and applies the coolify.json file that manages an environment.
package projectconfig

import (
	"database/sql"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/models"
)

// The values of ConfigRevisionStatus.
const (
	Planned         = "planned"
	WaitingApproval = "waiting_approval"
	Applying        = "applying"
	Applied         = "applied"
	Failed          = "failed"
	Superseded      = "superseded"
	Skipped         = "skipped"
)

// Link is an EnvironmentConfigLink, which can be unsaved.
type Link struct {
	*models.EnvironmentConfigLink
	Environment *models.Environment
	Team        int64
}

// LinkOf loads the environment and the team of a link.
func LinkOf(u *apiwrite.Unit, link *models.EnvironmentConfigLink) (*Link, error) {
	environment, err := models.Load[models.Environment](u.Ctx, "id=$1", link.EnvironmentID)
	if err != nil {
		return nil, err
	}
	if environment == nil {
		return nil, errors.New("the link has no environment")
	}
	team, err := models.Value[models.Project, int64](u.Ctx, "team_id", "id=$1", environment.ProjectID)
	return &Link{EnvironmentConfigLink: link, Environment: environment, Team: team}, err
}

// RevisionLink is $revision->link.
func RevisionLink(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision) (*Link, error) {
	link, err := models.Load[models.EnvironmentConfigLink](u.Ctx, "id=$1", revision.LinkID)
	if err != nil {
		return nil, err
	}
	if link == nil {
		return nil, sql.ErrNoRows
	}
	return LinkOf(u, link)
}

func (l *Link) IsGit() bool     { return l.Mode == "git" }
func (l *Link) Suspended() bool { return l.SuspendedAt != nil }

// Audit records a system.project_config event of the link.
func (l *Link) Audit(u *apiwrite.Unit, action string, user int64, more ...any) error {
	context := apiwrite.M("team_id", l.Team, "environment_uuid", l.Environment.UUID)
	for i := 0; i < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	context.Set("actor_id", user)
	return u.Audit("system.project_config."+action, context)
}

// QueuePlan is PlanEnvironmentConfigJob::dispatch().
func (l *Link) QueuePlan(u *apiwrite.Unit, trigger string) {
	l.queuePlan(u, handoff.Args{"trigger": trigger})
}

func (l *Link) queuePlan(u *apiwrite.Unit, args handoff.Args) {
	args["link"] = handoff.Model("EnvironmentConfigLink", l.ID)
	u.Dispatch(handoff.Job{Class: `App\Jobs\PlanEnvironmentConfigJob`, Args: args})
}

// QueueApply is ApplyEnvironmentConfigJob::dispatch().
func QueueApply(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision) {
	queueApply(u, revision, 0)
}

func queueApply(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision, delay time.Duration) {
	u.Dispatch(handoff.Job{Class: `App\Jobs\ApplyEnvironmentConfigJob`, Delay: delay, Args: handoff.Args{"revision": handoff.Model("EnvironmentConfigRevision", revision.ID)}})
}

// Disconnect is ConfigLinks::disconnect(). The resources and their keys stay.
func (l *Link) Disconnect(u *apiwrite.Unit, user int64) error {
	if err := l.Audit(u, "disconnected", user); err != nil {
		return err
	}
	waiting, err := models.List[models.EnvironmentConfigRevision](u.Ctx, "id", "link_id=$1 AND status IN ($2,$3)", l.ID, Planned, WaitingApproval)
	if err != nil {
		return err
	}
	var held []Held
	for _, revision := range waiting {
		for _, h := range HeldOf(revision) {
			held = add(held, h)
		}
	}
	if l.PendingPushedAt != nil {
		pending, _ := l.PendingHeldDeployments.Decode().([]any)
		for _, uuid := range pending {
			next := Held{apiwrite.String(uuid), phpvalue.Nullable(l.PendingCommitSha)}
			// A revision without a commit takes the commit of the push.
			if i := index(held, next.Application); i < 0 || held[i].Commit == nil {
				held = add(held, next)
			}
		}
	}
	if err := models.Delete(u.Ctx, l.EnvironmentConfigLink); err != nil {
		return err
	}
	if err := u.Commit(); err != nil {
		return err
	}
	return l.Deploy(u, held)
}
