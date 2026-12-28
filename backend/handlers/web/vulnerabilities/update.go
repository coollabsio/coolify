package vulnerabilities

import (
	"errors"
	"net/http"
	"strings"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/dbstart"
	"app/internal/deployqueue"
	"app/internal/dockerconf"
	"app/internal/envvars"
	"app/internal/services"
	"app/internal/vulnerabilities"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

// UpdateImage is UpdateImageFromSecurityCard::handle().
func UpdateImage(p *page) (toast, error) {
	in := p.c.Form()
	if err := validated(in, apiwrite.F("candidateRef", "required", "string", "max:2048"), apiwrite.F("ownerUuid", "nullable", "string", "max:255")); err != nil {
		return toast{}, err
	}
	if err := p.Authorize("update"); err != nil {
		return toast{}, err
	}
	owner := p.Owners[0]
	if p.Type == "service" {
		owner = nil
		for _, o := range p.Owners {
			if owner == nil && in.Filled("ownerUuid") && o.UUID == in.Text("ownerUuid") {
				owner = o
			}
		}
		if owner == nil {
			return toast{}, &webauth.Abort{Status: http.StatusNotFound}
		}
	}
	change, err := p.Change(owner, in.Text("candidateRef"))
	return p.update([]*vulnerabilities.ImageChange{change}, err)
}

// UpdateImages is UpdateImageFromSecurityCard::handleMerged().
func UpdateImages(p *page) (toast, error) {
	in := p.c.Form()
	if err := validated(in, apiwrite.F("actionKey", "required", "string", "max:2048")); err != nil {
		return toast{}, err
	}
	if err := p.Authorize("update"); err != nil {
		return toast{}, err
	}
	if p.Type != "service" {
		return toast{}, &webauth.Abort{Status: http.StatusNotFound}
	}
	return p.update(p.MergedChanges(in.Text("actionKey")))
}

// update is UpdateResourceImage.
func (p *page) update(changes []*vulnerabilities.ImageChange, err error) (toast, error) {
	var updated []string
	if err == nil {
		switch {
		case p.Type == "service":
			updated, err = p.updateService(changes)
		case p.Type == "database":
			updated, err = []string{p.Resource.UUID()}, p.updateDatabase(changes[0])
		case p.Resource.Text("build_pack") == "dockercompose":
			updated, err = []string{p.Resource.UUID()}, p.updateCompose(changes)
		default:
			updated, err = []string{p.Resource.UUID()}, p.updateApplication(changes[0])
		}
	}
	var refusal vulnerabilities.RefusedUpdate
	if errors.As(err, &refusal) {
		return failure(string(refusal)), nil // PHP keeps what it saved before the refusal.
	}
	if err != nil {
		return toast{}, err
	}
	all := []any{}
	for _, c := range changes {
		all = append(all, apiwrite.M("old_ref", c.Old, "new_ref", c.New, "kind", c.Kind))
	}
	event := apiwrite.M("team_id", p.Team, "resource_type", p.class(), "resource_uuid", p.Resource.UUID(), "resource_name", p.Resource.Text("name"),
		"updated_uuids", updated, "old_ref", changes[0].Old, "new_ref", changes[0].New, "kind", changes[0].Kind)
	if len(all) > 1 {
		event.Set("changes", all)
	}
	user := p.c.User
	event.Set("user_id", user.ID)
	event.Set("actor_id", user.ID)
	event.Set("actor_name", user.Name)
	event.Set("actor_email", user.Email)
	return success("Update started."), p.u.Audit("ui.image_scan.image_updated", event)
}

func (p *page) pin(c *vulnerabilities.ImageChange) error {
	pull, err := c.Pin()
	if err != nil {
		return err
	}
	return dockerconf.PutPin(p.c, p.cache(), p.class(), p.Resource.ID(), c.Old, pull)
}

func (p *page) forgetPins() error {
	return dockerconf.ForgetPins(p.c, p.cache(), p.class(), p.Resource.ID())
}

// undone is an update that did not start. restore puts the old configuration back in a new transaction.
func (p *page) undone(text string, cause error, restore func(*page) error) error {
	return &refused{failure(text), cause, func(u *apiwrite.Unit) error {
		again := *p
		again.u = u
		place := *p.Place
		record, err := webplace.First(u, p.Resource.Model.Type, "id", "id=$1", p.Resource.ID())
		if record == nil || err != nil {
			return err
		}
		place.Resource, again.Place = record, &place
		return errors.Join(restore(&again), p.forgetPins())
	}}
}

func (p *page) set(record *apiwrite.Record, field string, value any) error {
	if err := record.Set(field, value); err != nil {
		return err
	}
	return p.u.Save(record)
}

func (p *page) updateApplication(change *vulnerabilities.ImageChange) error {
	const field = "docker_registry_image_tag"
	old := p.Resource.Get(field)
	if change.SameTag() {
		if err := p.pin(change); err != nil {
			return err
		}
		return p.deploy(func(*page) error { return nil })
	}
	if err := p.set(p.Resource, field, change.Tag()); err != nil {
		return err
	}
	return p.deploy(func(p *page) error { return p.set(p.Resource, field, old) })
}

func (p *page) updateDatabase(change *vulnerabilities.ImageChange) error {
	old := p.Resource.Get("image")
	if change.SameTag() {
		if err := p.pin(change); err != nil {
			return err
		}
	} else if err := p.set(p.Resource, "image", change.WithTag(p.Resource.Text("image"))); err != nil {
		return err
	}
	// The restart reads the new image in its own transactions.
	if err := p.u.Commit(); err != nil {
		return err
	}
	reason, err := p.restartDatabase()
	if err != nil {
		reason = "The restart failed. Coolify kept the old image."
	}
	if reason == "" {
		return nil
	}
	return p.undone(reason, err, func(p *page) error {
		if change.SameTag() {
			return nil
		}
		return p.set(p.Resource, "image", old)
	})
}

func (p *page) restartDatabase() (reason string, err error) {
	env, err := webaction.Environment(p.c)
	if err != nil {
		return "", err
	}
	deps := dbstart.Deps{Env: env}
	database, err := dbstart.Load(p.c, deps, strings.TrimPrefix(p.class(), `App\Models\`), p.Resource.ID())
	if err != nil {
		return "", err
	}
	_, reason, err = deps.RestartNow(p.c, database)
	return reason, err
}

func (p *page) updateCompose(changes []*vulnerabilities.ImageChange) error {
	const field = "docker_compose_image_overrides"
	if changes[0].SameTag() {
		if err := p.pin(changes[0]); err != nil {
			return err
		}
	}
	plan, err := p.Plan(changes)
	if err != nil {
		return err
	}
	old := p.Resource.Get(field)
	var overrides any
	if plan.Overrides != nil {
		overrides = plan.Overrides
	}
	if err := p.set(p.Resource, field, overrides); err != nil {
		return err
	}
	variables, err := p.setVariables(plan.Variables)
	if err != nil {
		return err
	}
	return p.deploy(func(p *page) error { return errors.Join(p.set(p.Resource, field, old), p.resetVariables(variables)) })
}

func (p *page) deploy(restore func(*page) error) error {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return err
	}
	app, err := models.Of[models.Application](p.Resource)
	if err != nil {
		return err
	}
	result, err := deployqueue.Queue(p.u, deployqueue.Request{Application: app, UUID: uuid})
	switch {
	case err != nil:
		return p.undone("The deploy could not start. Coolify kept the old image.", err, restore)
	case result.Status == deployqueue.StatusQueued:
		return nil
	case result.Status == deployqueue.StatusSkipped:
		return p.undone("A deploy of this app is already queued. Try again when it is done.", nil, restore)
	case result.Message == "":
		return p.undone("The deploy could not be queued.", nil, restore)
	}
	return p.undone(result.Message, nil, restore)
}

// oldVariable is a variable before an update. A new one has no value.
type oldVariable struct {
	key     string
	value   *string
	created bool
}

func (p *page) variables() (*envvars.Owner, error) { return envvars.OwnerOf(p.u, p.Resource) }

func (p *page) setVariables(values []vulnerabilities.VariableValue) (old []oldVariable, err error) {
	owner, err := p.variables()
	if err != nil || len(values) == 0 {
		return nil, err
	}
	stored := make([]*models.EnvironmentVariable, len(values))
	for i, v := range values {
		before := oldVariable{key: v.Key, created: true}
		if stored[i], err = owner.Find(v.Key, false); err != nil {
			return nil, err
		}
		if stored[i] != nil {
			before.created = false
			if stored[i].IsShownOnce {
				return nil, vulnerabilities.RefusedUpdate("The variable " + v.Key + " is locked, so Coolify does not change it.")
			}
			if before.value, err = envvars.Value(p.u, stored[i]); err != nil {
				return nil, err
			}
			if before.value != nil && strings.Contains(*before.value, "{{") {
				return nil, vulnerabilities.RefusedUpdate("The variable " + v.Key + " refers to another variable. Change the version there.")
			}
		}
		old = append(old, before)
	}
	for i, v := range values {
		if stored[i] == nil {
			_, err = owner.Create(apiwrite.M("key", v.Key, "value", v.Value, "is_preview", false))
		} else {
			err = owner.Update(stored[i], apiwrite.M("value", v.Value))
		}
		if err != nil {
			return nil, err
		}
	}
	return old, nil
}

func (p *page) resetVariables(old []oldVariable) error {
	owner, err := p.variables()
	if err != nil {
		return err
	}
	for _, v := range old {
		stored, err := owner.Find(v.key, false)
		switch {
		case err != nil:
			return err
		case stored == nil:
			continue
		case v.created:
			err = owner.Delete(stored)
		case v.value == nil:
			err = owner.Update(stored, apiwrite.M("value", nil))
		default:
			err = owner.Update(stored, apiwrite.M("value", *v.value))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *page) updateService(changes []*vulnerabilities.ImageChange) ([]string, error) {
	if _, running, err := databaseops.RunningActivity(p.u, p.Resource.UUID()); err != nil {
		return nil, err
	} else if running {
		return nil, vulnerabilities.RefusedUpdate("A start of this service is running. Try again when it is done.")
	}
	if changes[0].SameTag() {
		if err := p.pin(changes[0]); err != nil {
			return nil, err
		}
	}
	plan, err := p.Plan(changes)
	if err != nil {
		return nil, err
	}
	source, images := p.Resource.Get("docker_compose_raw"), map[vulnerabilities.PartImage]any{}
	if plan.Source != "" {
		if err := p.set(p.Resource, "docker_compose_raw", plan.Source); err != nil {
			return nil, err
		}
		for _, part := range plan.Parts {
			if images[part], err = p.setImage(part, part.New); err != nil {
				return nil, err
			}
		}
	}
	variables, err := p.setVariables(plan.Variables)
	if err != nil {
		return nil, err
	}
	service, err := models.Of[models.Service](p.Resource)
	if err != nil {
		return nil, err
	}
	if _, err := services.Start(&apiwrite.Call{Unit: p.u, R: p.c.R}, service, services.Options{Pull: true, StopFirst: true}); err != nil {
		return nil, p.undone("The restart failed. Coolify kept the old image.", err, func(p *page) error {
			if plan.Source != "" {
				if err := p.set(p.Resource, "docker_compose_raw", source); err != nil {
					return err
				}
				for _, part := range plan.Parts {
					if _, err := p.setImage(part, images[part]); err != nil {
						return err
					}
				}
			}
			return p.resetVariables(variables)
		})
	}
	return plan.Updated, nil
}

// setImage gives the old image of a part of a service.
func (p *page) setImage(part vulnerabilities.PartImage, image any) (old any, err error) {
	kind := map[string]string{"ServiceApplication": "service_application", "ServiceDatabase": "service_database"}[part.Model]
	record, err := webplace.First(p.u, kind, "id", "id=$1", part.ID)
	if err != nil || record == nil {
		return nil, err
	}
	old = record.Get("image")
	return old, p.set(record, "image", image)
}
