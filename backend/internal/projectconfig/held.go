package projectconfig

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// Held is a deployment of a push that waits until the file of the same push is applied.
type Held struct {
	Application string
	Commit      any // nil or string
}

// HeldOf reads the held deployments of a revision.
func HeldOf(revision *models.EnvironmentConfigRevision) []Held {
	list, _ := revision.HeldDeployments.Decode().([]any)
	var held []Held
	for _, item := range list {
		if entry, ok := item.(*apiwrite.Map); ok {
			held = append(held, Held{apiwrite.String(entry.Get("application_uuid")), entry.Get("commit_sha")})
		}
	}
	return held
}

// add keeps the position of an application that already waits and takes the newer commit.
func add(held []Held, next Held) []Held {
	if i := index(held, next.Application); i >= 0 {
		held[i] = next
		return held
	}
	return append(held, next)
}

func index(held []Held, application string) int {
	return slices.IndexFunc(held, func(h Held) bool { return h.Application == application })
}

// Deploy is HeldDeployments::deployEach(): it queues each application that is still in the environment of the link.
func (l *Link) Deploy(u *apiwrite.Unit, held []Held) error {
	for _, h := range held {
		app, err := l.application(u, h.Application)
		if err != nil {
			return err
		}
		if app == nil {
			continue
		}
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		result, err := deployqueue.Queue(u, deployqueue.Request{
			Application: app, UUID: uuid, Commit: apiwrite.String(h.Commit), Webhook: true,
			// The file is applied, so no push holds this deployment.
			WaitsForConfig: func(*apiwrite.Unit, *models.Application) (bool, error) { return false, nil },
		})
		if err != nil {
			return err
		}
		if result.Status == deployqueue.StatusFull {
			if err := recordFailed(u, app, h.Commit, "The deployment after the coolify.json apply was not queued: "+result.Message); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *Link) application(u *apiwrite.Unit, uuid string) (*models.Application, error) {
	return models.Load[models.Application](u.Ctx, "environment_id=$1 AND uuid=$2", l.EnvironmentID, uuid)
}

func recordFailed(u *apiwrite.Unit, app *models.Application, commit any, message string) error {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return err
	}
	if commit == nil {
		commit = "HEAD"
	}
	table := sqltext.SQL("standalone_dockers")
	if phpvalue.OrEmpty(app.DestinationType) == `App\Models\SwarmDocker` {
		table = "swarm_dockers"
	}
	servers, err := models.List[models.Server](u.Ctx, "id", "id=(SELECT server_id FROM "+table+" WHERE id=$1)", app.DestinationID)
	if err != nil {
		return err
	}
	attributes := apiwrite.M("application_id", app.ID, "application_name", app.Name, "server_id", nil, "server_name", nil,
		"destination_id", phpvalue.Nullable(app.DestinationID), "deployment_uuid", uuid, "commit", commit, "is_webhook", true, "status", deployqueue.Failed)
	if len(servers) == 1 {
		attributes.Set("server_id", servers[0].ID)
		attributes.Set("server_name", servers[0].Name)
	}
	deployment, err := models.Create[models.ApplicationDeploymentQueue](u.Ctx, attributes)
	if err != nil {
		return err
	}
	return deployqueue.LogOf(deployment).Add(u, deployqueue.Entry{Text: message, Error: true})
}

// Fail is ConfigRevisions::fail(): it marks the revision failed, fails its held deployments and notifies the team. With
// from, it changes only a revision that still has one of these statuses.
func (l *Link) Fail(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision, reason string, from ...string) error {
	if len(from) > 0 {
		failed, err := move(u, revision.ID, from, Failed, ", error=$5", reason)
		if err != nil || !failed {
			return err
		}
		if err := models.Refresh(u.Ctx, revision); err != nil {
			return err
		}
	} else if err := models.Update(u.Ctx, revision, apiwrite.M("status", Failed, "error", reason)); err != nil {
		return err
	}
	for _, h := range HeldOf(revision) {
		app, err := l.application(u, h.Application)
		if err != nil {
			return err
		}
		if app == nil {
			continue
		}
		if err := recordFailed(u, app, h.Commit, "coolify.json was not applied: "+reason); err != nil {
			return err
		}
	}
	if revision.Trigger != "api" {
		l.notify(u, revision, "ConfigApplyFailed")
	}
	return nil
}

func (l *Link) notify(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision, class string) {
	u.Dispatch(handoff.Job{Class: `App\Notifications\ProjectConfig\` + class, Args: handoff.Args{
		"notifiable": handoff.Model("Team", l.Team), "revision": handoff.Model("EnvironmentConfigRevision", revision.ID),
	}})
}
