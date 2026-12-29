package services

import (
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

const (
	keptRevisions   = 5
	templateChanged = "The template changed while you were reviewing it. Review the latest changes and try again."
	templateApplied = "Template changes applied. Redeploy the service for them to take effect."
)

// Template is the section that compares a service with its template.
var Template = resources.Section{Component: "ServiceTemplate", Props: templateProps}

// serviceTemplate is the entry of a service in the template catalog.
type serviceTemplate struct {
	found bool
	// latest is the Compose file, or nil when the entry has none.
	latest  *string
	updated any
	// hash is TemplateUpdateChecker::currentHash(), or nil.
	hash any
}

func templateOf(p *resources.Page) (t serviceTemplate, err error) {
	entries, err := composestore.Catalog(p.Unit)
	if err != nil {
		return t, err
	}
	name := p.Record.Text("service_type")
	var entry *phpvalue.Map
	for _, item := range entries {
		if item.Key == name {
			entry, t.found = item.Data, true
		}
	}
	if entry == nil {
		return t, nil
	}
	if encoded, ok := entry.Get("compose").(string); ok {
		if raw, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			t.latest = new(string(raw))
			if encoded != "" && name != "" {
				t.hash = compose.Fingerprint(string(raw))
			}
		}
	}
	if raw, ok := entry.Get("template_last_updated_at").(string); ok && raw != "" {
		if at, err := time.Parse(time.RFC3339, raw); err == nil {
			t.updated = at.Format("Jan 2, 2006")
		}
	}
	return t, nil
}

func (t serviceTemplate) hunks(current string) []compose.Hunk {
	if t.latest == nil {
		return []compose.Hunk{}
	}
	return compose.Diff(current, *t.latest)
}

func (t serviceTemplate) merged(current string, accepted []int64) string {
	if t.latest == nil {
		return current
	}
	return compose.ApplyHunks(current, *t.latest, accepted)
}

func templateProps(p *resources.Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	template, err := templateOf(p)
	if err != nil {
		return nil, err
	}
	current, latest := p.Record.Text("docker_compose_raw"), ""
	if template.latest != nil {
		latest = *template.latest
	}
	hunks, revisions := []compose.Hunk{}, []inertia.Props{}
	if template.found {
		hunks = template.hunks(current)
		list, err := models.List[models.ServiceTemplateRevision](p.Unit.Ctx, "id DESC LIMIT 5", "service_id=$1", p.Record.ID())
		if err != nil {
			return nil, err
		}
		for _, revision := range list {
			var created time.Time
			if revision.CreatedAt != nil {
				created = *revision.CreatedAt
			}
			revisions = append(revisions, inertia.P("id", revision.ID, "createdAt", created.Format(time.DateTime), "createdAtHuman", phptime.Ago(created, p.App.Now()), "compose", revision.DockerComposeRaw))
		}
	}
	url := func(name string) string { return p.Link("template." + name) }
	props := inertia.P("canUpdate", update, "hasTemplate", template.found, "updateAvailable", template.hash != nil && template.hash != p.Record.Raw("template_reference_hash"),
		"latestUpdatedAt", template.updated, "reviewedHash", template.hash, "composeHidden", false, "currentCompose", current, "latestCompose", latest, "hunks", hunks, "keep", keptRevisions, "revisions", revisions,
		"urls", inertia.P("dismiss", url("dismiss"), "seed", url("seed"), "apply", url("apply"), "replaceAll", url("replace-all"), "applyEditor", url("apply-editor"), "restore", url("restore")))
	if !p.CanIgnoringFile() {
		// The Compose files can contain secrets, so a user who can only read the service gets none of them.
		return props.With("currentCompose", "").With("latestCompose", "").With("hunks", []compose.Hunk{}).With("revisions", []inertia.Props{}).With("composeHidden", true), nil
	}
	return props, nil
}

func DismissTemplate(p *resources.Page) (*webauth.Response, error) {
	template, err := templateOf(p)
	if err != nil {
		return nil, err
	}
	if err := p.Record.Set("template_dismissed_hash", template.hash); err != nil {
		return nil, err
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Update dismissed. You will be notified when a newer version ships.")
}

var acceptedRules = []apiwrite.FieldRules{apiwrite.F("accepted", "array"), apiwrite.F("accepted.*", "integer|min:0")}

func acceptedHunks(in apiwrite.Input) (accepted []int64) {
	for _, index := range phpvalue.Items(in.Get("accepted")) {
		accepted = append(accepted, apiwrite.Int(index))
	}
	return accepted
}

func SeedTemplate(p *resources.Page) (*webauth.Response, error) {
	if !p.CanIgnoringFile() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	in, err := resourcepage.Validate(p.Context, acceptedRules...)
	if err != nil {
		return nil, err
	}
	template, err := templateOf(p)
	if err != nil {
		return nil, err
	}
	content := p.Record.Text("docker_compose_raw")
	if accepted := acceptedHunks(in); len(accepted) > 0 {
		content = template.merged(content, accepted)
	} else if template.latest != nil && *template.latest != "" {
		content = *template.latest
	}
	return p.JSON(200, inertia.P("content", content))
}

// reviewed validates a form about the version of the template that the user saw. It gives the answer when another version
// came out.
func reviewed(p *resources.Page, more ...apiwrite.FieldRules) (in apiwrite.Input, t serviceTemplate, stale *webauth.Response, err error) {
	if in, err = resourcepage.Validate(p.Context, append([]apiwrite.FieldRules{apiwrite.F("reviewedHash", "nullable|string|max:255")}, more...)...); err != nil {
		return in, t, nil, err
	}
	if t, err = templateOf(p); err != nil {
		return in, t, nil, err
	}
	if t.hash != in.Get("reviewedHash") {
		stale, err = resourcepage.Answer(p.Context, inertia.P("reset", true), resourcepage.Failure(templateChanged))
	}
	return in, t, stale, err
}

func ApplyTemplate(p *resources.Page) (*webauth.Response, error) {
	in, template, stale, err := reviewed(p, acceptedRules...)
	if err != nil || stale != nil {
		return stale, err
	}
	accepted := acceptedHunks(in)
	if len(accepted) == 0 || template.latest == nil {
		return resourcepage.Answer(p.Context, nil)
	}
	return persistTemplate(p, template.merged(p.Record.Text("docker_compose_raw"), accepted), template.hash, nil, templateApplied)
}

func ReplaceTemplate(p *resources.Page) (*webauth.Response, error) {
	_, template, stale, err := reviewed(p)
	if err != nil || stale != nil {
		return stale, err
	}
	current := p.Record.Text("docker_compose_raw")
	var all []int64
	for _, hunk := range template.hunks(current) {
		all = append(all, int64(hunk.Index))
	}
	if len(all) == 0 {
		return resourcepage.Answer(p.Context, nil)
	}
	return persistTemplate(p, template.merged(current, all), template.hash, nil, templateApplied)
}

func ApplyTemplateEditor(p *resources.Page) (*webauth.Response, error) {
	in, template, stale, err := reviewed(p, apiwrite.F("content", "nullable|string"))
	if err != nil || stale != nil {
		return stale, err
	}
	return persistTemplate(p, in.Text("content"), template.hash, nil, templateApplied)
}

func RestoreRevision(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("revisionId", "required|integer"))
	if err != nil {
		return nil, err
	}
	revision, err := models.First[models.ServiceTemplateRevision](p.Unit.Ctx, "", "service_id=$1 AND id=$2", p.Record.ID(), apiwrite.Int(in.Get("revisionId")))
	if err != nil {
		return nil, err
	}
	if revision == nil {
		return resources.Error(p.Context, "The revision was not found.")
	}
	return persistTemplate(p, revision.DockerComposeRaw, phpvalue.Nullable(revision.TemplateReferenceHash), revision, "Compose restored. Redeploy the service for it to take effect.")
}

// persistTemplate is ServiceTemplateUpdate::persist(): it saves the Compose file and keeps the previous one.
func persistTemplate(p *resources.Page, source string, hash any, restored *models.ServiceTemplateRevision, message string) (*webauth.Response, error) {
	if err := compose.Validate(source); err != nil {
		if refused, ok := errors.AsType[*compose.Error](err); ok {
			return resources.Error(p.Context, phpvalue.EscapeHTML("The compose is not valid: "+refused.Message))
		}
		return nil, err
	}
	err := resourcepage.InTransaction(p, func() error {
		_, err := models.Create[models.ServiceTemplateRevision](p.Unit.Ctx, apiwrite.M("docker_compose_raw", p.Record.Text("docker_compose_raw"), "template_reference_hash", p.Record.Raw("template_reference_hash"), "service_id", p.Record.ID()))
		if err != nil {
			return err
		}
		if restored != nil {
			if err := models.Delete(p.Unit.Ctx, restored); err != nil {
				return err
			}
		}
		old, err := models.List[models.ServiceTemplateRevision](p.Unit.Ctx, "id DESC OFFSET 5", "service_id=$1", p.Record.ID())
		if err != nil {
			return err
		}
		for _, revision := range old {
			if err := models.Delete(p.Unit.Ctx, revision); err != nil {
				return err
			}
		}
		if err := p.Record.Fill(apiwrite.M("docker_compose_raw", source, "template_reference_hash", hash, "template_dismissed_hash", nil)); err != nil {
			return err
		}
		if err := p.Unit.Save(p.Record); err != nil {
			return err
		}
		_, err = composestore.ParseService(p.Unit, p.Record)
		return err
	})
	if refused, ok := errors.AsType[*compose.Error](err); ok {
		return resources.Error(p.Context, phpvalue.EscapeHTML(refused.Message))
	}
	if err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("reset", true), resourcepage.Success(message))
}
