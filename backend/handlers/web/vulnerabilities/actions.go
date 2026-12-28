package vulnerabilities

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/phpvalue"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

const movedServer = "Another Coolify instance manages this server now."

// Scan is StartResourceImageScan.
func Scan(p *page) (toast, error) {
	if err := p.Authorize("update"); err != nil {
		return toast{}, err
	}
	running, _, err := p.progress()
	switch {
	case err != nil:
		return toast{}, err
	case running:
		return failure("A scan is already running."), nil
	case p.Server != nil && p.Server.Moved:
		return failure(movedServer), nil
	case p.Off != "":
		return failure("Image scanning is off for this resource."), nil
	}
	images := []string{}
	if p.Type == "application" {
		if images, err = p.ApplicationImages(); err != nil {
			return toast{}, err
		}
		if len(images) == 0 {
			return failure("Deploy the app first."), nil
		}
	}
	started, err := p.c.Attempt("image-scan-now:"+p.class()+":"+apiwrite.String(p.Resource.ID()), 1, 60, func() error {
		for _, o := range p.Owners {
			if p.Type != "application" && !o.Target {
				continue
			}
			// Marked first, so the page shows the scan before a worker starts it.
			if err := imagescan.PutProgress(p.c, p.cache(), o, "queued", "queued", p.c.App.Now(), imagescan.MaxLock); err != nil {
				return err
			}
			if err := p.cache().Forget(p.c, imagescan.ErrorKey(o)); err != nil {
				return err
			}
		}
		p.u.Dispatch(handoff.Job{Class: `App\Jobs\ScanResourceImagesJob`, Args: handoff.Args{
			"resource": handoff.Model(strings.TrimPrefix(p.class(), `App\Models\`), p.Resource.ID()), "deploymentQueueId": nil, "imageRefs": images,
			"retryWhenImageMissing": false, "baseImageRef": nil, "pullWhenMissing": true,
		}})
		return nil
	})
	if err != nil {
		return toast{}, err
	}
	if !started {
		return failure("A scan started less than a minute ago. Try again later."), nil
	}
	return success("Scan started"), p.u.Audit("ui.image_scan.scan_now", apiwrite.M("team_id", p.Team, "resource_type", p.class(), "resource_uuid", p.Resource.UUID()))
}

// invalidIgnore is a failed check of the ignore action. The modal shows its first message.
type invalidIgnore struct{ errs *apiwrite.Errors }

func (e *invalidIgnore) Error() string { return "invalid ignore" }

func invalidField(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return &invalidIgnore{errs}
}

func withoutControls(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// Ignore is IgnoreImageScanFinding.
func Ignore(p *page) (toast, error) {
	in := p.c.Form()
	if err := validated(in, apiwrite.F("target", "required", "string", "max:1024"), apiwrite.F("kind", "required", "string"), apiwrite.F("scope", "required", "string"),
		apiwrite.F("expires", "required", "string"), apiwrite.F("reason", "present", "nullable", "string"), apiwrite.F("owner", "nullable", "string", "max:255")); err != nil {
		return toast{}, err
	}
	if err := p.Authorize("update"); err != nil {
		return toast{}, err
	}
	kind, scope, expires, target := in.Text("kind"), in.Text("scope"), in.Text("expires"), in.Text("target")
	if scope == "team" && !p.teamWide() {
		return toast{}, &webauth.Abort{Status: http.StatusForbidden}
	}
	var id, name any
	switch kind {
	case "vulnerability":
		id = target
	case "package":
		target = withoutControls(target)
		name = target
	}
	reason := phpvalue.Trim(in.Text("reason"))
	data := apiwrite.Input{Map: apiwrite.M("kind", kind, "scope", scope, "expires", expires, "vulnerability_id", id, "package", name, "reason", reason)}
	if errs := data.Validate(nil, apiwrite.F("vulnerability_id", "nullable", `regex:/^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$/`, "required_without:package"),
		apiwrite.F("package", "nullable", "string", "max:214", "required_without:vulnerability_id"), apiwrite.F("reason", "required", "string", "max:500"),
		apiwrite.F("kind", "required", "in:vulnerability,package"), apiwrite.F("scope", "required", "in:resource,team"),
		apiwrite.F("expires", "required", "in:30,90,never")); errs.Any() {
		return toast{}, &invalidIgnore{errs}
	}
	var owner *vulnerabilities.Owner
	for _, o := range p.Owners {
		if owner == nil && (p.Type != "service" || o.UUID == in.Text("owner")) {
			owner = o
		}
	}
	if owner == nil {
		return toast{}, webauth.NotFound
	}
	count, mustExpire := p.Matching(owner, kind == "package", target)
	if count == 0 {
		field := "vulnerability_id"
		if kind == "package" {
			field = "package"
		}
		return toast{}, invalidField(field, "This is not in the scan results.")
	}
	if expires == "never" && mustExpire {
		return toast{}, invalidField("expires", "Attackers are using or are likely to use this problem, so its ignore must expire. Choose 30 or 90 days.")
	}
	var class, resource, uuid, until, untilISO any
	if scope == "resource" {
		class, resource, uuid = owner.Morph(), owner.ID, owner.UUID
	}
	if expires != "never" {
		at := p.c.App.Now().UTC().AddDate(0, 0, int(apiwrite.Int(expires)))
		until, untilISO = at.Format(time.DateTime), at.Format("2006-01-02T15:04:05+00:00")
	}
	if _, err := models.Create[models.ImageScanIgnore](p.u.Ctx, apiwrite.M("team_id", p.Team, "resource_type", class, "resource_id", resource, "vulnerability_id", id, "package", name, "reason", reason,
		"expires_at", until, "created_by", p.c.User.ID)); err != nil {
		return toast{}, err
	}
	if err := vulnerabilities.RefreshResource(p.u, p.Team, p.Type, p.Resource.UUID()); err != nil {
		return toast{}, err
	}
	if scope == "team" {
		p.u.Dispatch(handoff.Job{Class: `App\Jobs\RefreshImageScanSummariesJob`, Args: handoff.Args{"teamId": p.Team, "serverId": nil}})
	}
	return success("Ignored"), p.u.Audit("ui.image_scan.ignore_added", apiwrite.M("team_id", p.Team, "resource_type", class, "resource_uuid", uuid,
		"vulnerability_id", id, "package", name, "expires_at", untilISO))
}

// Rebuild is RebuildRunningCommit: it builds the running commit again without cache.
func Rebuild(p *page) (toast, error) {
	if p.Type != "application" {
		return toast{}, webauth.NotFound
	}
	if err := p.Authorize("deploy"); err != nil {
		return toast{}, err
	}
	if p.Resource.ID() == 0 {
		return toast{}, &webauth.Abort{Status: http.StatusForbidden, Message: "Coolify does not rebuild its own resources."}
	}
	deployment, _, known, err := p.running()
	switch {
	case err != nil:
		return toast{}, err
	case deployment == nil:
		return failure("Deploy the app first."), nil
	case !known:
		return failure("Coolify does not know which commit runs now. Redeploy the app first."), nil
	}
	var id int64
	if deployment.ServerID != nil {
		id = *deployment.ServerID
	}
	server, err := p.deploymentServer(id)
	switch {
	case err != nil:
		return toast{}, err
	case server == nil:
		return failure("The server of the running deployment is no longer one of this app."), nil
	case server.IsTransferredAway():
		return failure(movedServer), nil
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return toast{}, err
	}
	app, err := models.Of[models.Application](p.Resource)
	if err != nil {
		return toast{}, err
	}
	request := deployqueue.Request{Application: app, UUID: uuid, Commit: deployment.Commit, Force: true, GitType: deployment.GitType, Server: server,
		OnlyThisServer: deployment.OnlyThisServer, ImageTag: deployment.DockerRegistryImageTag}
	if network := deployment.DestinationID; network != nil {
		if request.Destination, err = webplace.First(p.u, "standalone_docker", "id", "id=$1 AND server_id=$2", apiwrite.Int(*network), server.ID); err != nil {
			return toast{}, err
		}
	}
	result, err := deployqueue.Queue(p.u, request)
	if missing, ok := errors.AsType[*deployqueue.MissingImage](err); ok {
		return toast{"error", "The rebuild did not start.", missing.Message}, nil
	}
	if err != nil {
		return toast{}, &refused{failure("The rebuild could not start."), err, nil}
	}
	if result.Status != deployqueue.StatusQueued {
		return toast{"error", "The rebuild did not start.", result.Message}, nil
	}
	return success("Rebuild started."), p.u.Audit("ui.image_scan.rebuild", apiwrite.M("team_id", p.Team, "resource_type", p.class(), "resource_uuid", p.Resource.UUID(),
		"commit", deployment.Commit))
}

// deploymentServer is Application::deploymentServer(). It is nil when the application does not run on the server anymore.
func (p *page) deploymentServer(id int64) (*models.Server, error) {
	return models.First[models.Server](p.u.Ctx, "id", `id=$1 AND (id=$2 OR id IN (SELECT server_id FROM additional_destinations WHERE application_id=$3))`, id, p.Owners[0].Server, p.Resource.ID())
}

// RemoveOverride is RemoveComposeImageOverride: the next deploy uses the image of the Compose file again.
func RemoveOverride(p *page) (toast, error) {
	in := p.c.Form()
	if err := validated(in, apiwrite.F("service", "required", "string", "max:255")); err != nil {
		return toast{}, err
	}
	if err := p.Authorize("update"); err != nil {
		return toast{}, err
	}
	if p.Type != "application" || p.Resource.Text("build_pack") != "dockercompose" {
		return toast{}, webauth.NotFound
	}
	if p.Server != nil && p.Server.Moved {
		return failure(movedServer), nil
	}
	service := in.Text("service")
	stored, _ := p.Resource.Get("docker_compose_image_overrides").(*apiwrite.Map)
	if stored.Get(service) == nil {
		return toast{}, nil
	}
	rest := apiwrite.M()
	for _, key := range stored.Keys() {
		if key != service {
			rest.Set(key, stored.Get(key))
		}
	}
	var overrides any
	if rest.Len() > 0 {
		overrides = rest
	}
	if err := p.Resource.Set("docker_compose_image_overrides", overrides); err != nil {
		return toast{}, err
	}
	if err := p.u.Save(p.Resource); err != nil {
		return toast{}, err
	}
	return success("The next deploy uses the image of the compose file."), p.u.Audit("ui.image_scan.image_override_removed", apiwrite.M("team_id", p.Team,
		"resource_type", p.class(), "resource_uuid", p.Resource.UUID(), "service", service, "user_id", p.c.User.ID))
}
