package projectconfig

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

// placement is EnvironmentConfigLink::defaultPlacement().
func (l *Link) placement(u *apiwrite.Unit) (DefaultPlacement, error) {
	server, err := models.Load[models.Server](u.Ctx, "id=$1", l.ReadServerID)
	if err != nil || server == nil {
		return DefaultPlacement{}, err
	}
	place := DefaultPlacement{Server: server.Name}
	kind := "standalone_docker"
	if phpvalue.OrEmpty(l.DestinationType) == `App\Models\SwarmDocker` {
		kind = "swarm_docker"
	}
	destinations, err := u.List(kind, "id", "id=$1 AND server_id=$2", l.DestinationID, server.ID)
	if err != nil || len(destinations) == 0 {
		return place, err
	}
	var count int
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT (SELECT count(*) FROM standalone_dockers WHERE server_id=$1)+(SELECT count(*) FROM swarm_dockers WHERE server_id=$1)", server.ID).Scan(&count)
	if count > 1 {
		place.Destination = destinations[0].Text("network")
	}
	return place, err
}

// LinkFor is the link of an environment, or an unsaved API link.
func LinkFor(u *apiwrite.Unit, environment int64) (*Link, error) {
	link, err := models.Load[models.EnvironmentConfigLink](u.Ctx, "environment_id=$1", environment)
	if err != nil {
		return nil, err
	}
	if link != nil {
		return LinkOf(u, link)
	}
	return unsavedLink(u, apiwrite.M("environment_id", environment, "mode", "api"))
}

func unsavedLink(u *apiwrite.Unit, attributes *apiwrite.Map) (*Link, error) {
	record := u.New("environment_config_link")
	if err := record.Fill(attributes); err != nil {
		return nil, err
	}
	link, err := models.Of[models.EnvironmentConfigLink](record)
	if err != nil {
		return nil, err
	}
	return LinkOf(u, link)
}

// Resolve is ConfigRevisions::resolve(). The error of a wrong file is Problems.
func (l *Link) Resolve(u *apiwrite.Unit, raw string) (*Environment, error) {
	document, err := Parse(raw, false)
	if err != nil {
		return nil, err
	}
	var environment *Environment
	if l.IsGit() {
		environment, err = document.ForBranch(phpvalue.OrEmpty(l.Branch))
	} else {
		environment, err = document.ForEnvironment(l.Environment.Name)
	}
	if err != nil {
		return nil, err
	}
	place, err := l.placement(u)
	environment.place(place)
	return environment, err
}

// File is a file to plan.
type File struct {
	Raw, Trigger string
	Commit       any // nil or string
	Held         []Held
}

func heldValue(held []Held) any {
	if len(held) == 0 {
		return nil
	}
	list := make([]any, len(held))
	for i, h := range held {
		list[i] = apiwrite.M("application_uuid", h.Application, "commit_sha", h.Commit)
	}
	return list
}

// Record is ConfigRevisions::record(): it plans a file and stores the plan as a revision.
func (c *Context) Record(f File) (*models.EnvironmentConfigRevision, error) {
	attributes := apiwrite.M("link_id", c.Link.ID, "trigger", f.Trigger, "commit_sha", f.Commit, "file_hash", hash(f.Raw), "file_contents", f.Raw,
		"created_by", nil, "held_deployments", heldValue(f.Held))
	if c.Actor {
		attributes.Set("created_by", c.P.UserID)
	}
	environment, err := c.Link.Resolve(c.Unit, f.Raw)
	var problems Problems
	if errors.As(err, &problems) {
		attributes.Set("status", Failed)
		attributes.Set("error", problems.Error())
		attributes.Set("plan", apiwrite.M("errors", problems.View()))
		return models.Create[models.EnvironmentConfigRevision](c.Ctx, attributes)
	}
	if err != nil {
		return nil, err
	}
	plan, err := c.Plan(environment)
	if err != nil {
		return nil, err
	}
	attributes.Set("format_version", formatVersion)
	attributes.Set("state_hash", plan.StateHash)
	attributes.Set("plan", plan.View())
	attributes.Set("status", c.status(plan))
	if len(plan.Errors) > 0 {
		attributes.Set("error", plan.Errors.Error())
	}
	revision, err := models.Create[models.EnvironmentConfigRevision](c.Ctx, attributes)
	if err == nil && revision.Status == WaitingApproval && f.Trigger != "api" {
		c.Link.notify(c.Unit, revision, "ConfigApprovalNeeded")
	}
	return revision, err
}

func (c *Context) status(plan *Plan) string {
	switch {
	case len(plan.Errors) > 0:
		return Failed
	case plan.Destructive() || !c.Link.AutoApply && len(plan.Changes) > 0:
		return WaitingApproval
	}
	return Planned
}

// SupersedeOlder replaces the older plans of the link. Their held deployments move to this revision.
func SupersedeOlder(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision) error {
	older, err := models.List[models.EnvironmentConfigRevision](u.Ctx, "id", "link_id=$1 AND id<$2 AND status IN ($3,$4)", revision.LinkID, revision.ID, Planned, WaitingApproval)
	if err != nil || len(older) == 0 {
		return err
	}
	held := HeldOf(revision)
	for _, old := range older {
		for _, h := range HeldOf(old) {
			if index(held, h.Application) < 0 {
				held = append(held, h)
			}
		}
		if err := models.Update(u.Ctx, old, apiwrite.M("status", Superseded)); err != nil {
			return err
		}
	}
	value := heldValue(held)
	if value == nil {
		value = []any{}
	}
	return models.Update(u.Ctx, revision, apiwrite.M("held_deployments", value))
}

// Settle is ConfigLinks::dispatchWhenPlanned(): it applies a safe plan, and reports a failed one.
func (l *Link) Settle(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision) error {
	switch {
	case revision.Status == Failed:
		return l.Fail(u, revision, phpvalue.OrEmpty(revision.Error))
	case revision.Status == Planned && !l.Suspended():
		QueueApply(u, revision)
	}
	return nil
}

// LatestFile is the newest file of the link. ok is false without one.
func (l *Link) LatestFile(u *apiwrite.Unit) (raw string, ok bool, err error) {
	revision, err := models.First[models.EnvironmentConfigRevision](u.Ctx, "id DESC", "link_id=$1 AND file_contents IS NOT NULL", l.ID)
	if err != nil || revision == nil {
		return "", false, err
	}
	return revision.FileContents.Text(u.Crypt), true, nil
}

// LatestCommit is the commit of the newest revision, or nil.
func (l *Link) LatestCommit(u *apiwrite.Unit) (any, error) {
	revision, err := models.First[models.EnvironmentConfigRevision](u.Ctx, "id DESC", "link_id=$1", l.ID)
	if err != nil || revision == nil {
		return nil, err
	}
	return phpvalue.Nullable(revision.CommitSha), nil
}
