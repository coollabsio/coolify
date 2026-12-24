package deploy

import (
	"log"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/proxy"
)

// onlyPHP is the reason why PHP must run this deployment, "" when Go can. It runs before the first change.
func (d *deployment) onlyPHP() (reason string) {
	if err := attemptRun(func() { reason = d.phpReason() }); err != nil {
		return "the deployment cannot be checked: " + err.Error()
	}
	return reason
}

func (d *deployment) phpReason() string {
	switch s := d.server.Settings; {
	case d.server.swarm():
		return "the server is a Docker Swarm server"
	case !s.Reachable && !s.ForceDisabled && !d.server.HasPlaceholderIP():
		return "the server is unreachable, and PHP checks its connection again"
	case d.buildPack == "dockercompose" && apiwrite.Int(d.application.Raw("compose_parsing_version")) != 5:
		return "the Compose application uses an old parser"
	}
	class, id := d.application.Model.Class, d.application.ID()
	if d.cached("image-scan:start-pin:" + class + ":" + php.String(int(id))) {
		return "a scanned image waits for the start of the application"
	}
	var bypassed bool
	gate := ""
	d.tx(func(u *apiwrite.Unit) error {
		if err := u.Tx.QueryRowContext(u.Ctx, `SELECT EXISTS(SELECT 1 FROM application_deployment_queues q WHERE q.id=$1 AND (q.scan_gate_bypassed_by IS NOT NULL
 OR EXISTS(SELECT 1 FROM application_deployment_queues p WHERE p.deployment_uuid=q.parent_deployment_uuid AND p.application_id=q.application_id AND p.scan_gate_bypassed_by IS NOT NULL)))`, d.id).Scan(&bypassed); err != nil {
			return err
		}
		if !yes(d.setting, "is_image_scan_enabled") {
			return nil
		}
		server, err := d.destinationServer(u)
		if err != nil {
			return err
		}
		// Each level replaces the rule of the level above it.
		return u.Tx.QueryRowContext(u.Ctx, `SELECT coalesce(
 (SELECT gate_mode FROM image_scan_policies WHERE scope_type=$1 AND scope_id=$2 LIMIT 1),
 (SELECT gate_mode FROM image_scan_policies WHERE scope_type='App\Models\Server' AND scope_id=$3 LIMIT 1),
 (SELECT gate_mode FROM image_scan_policies WHERE scope_type='App\Models\Team' AND scope_id=$4 LIMIT 1),
 (SELECT gate_mode FROM (SELECT gate_mode FROM image_scan_policies WHERE scope_type IS NULL ORDER BY id LIMIT 1) instance), 'off')`,
			class, id, server, d.team).Scan(&gate)
	})
	switch {
	case bypassed:
		return "a user deploys the image without the scan gate"
	case gate != "" && gate != "off":
		return "the scan gate checks the image"
	}
	return ""
}

// destinationServer is the main server of the application, nil without one. The deployment can run on another server.
func (d *deployment) destinationServer(u *apiwrite.Unit) (id *int64, err error) {
	table := "standalone_dockers"
	if d.application.Raw("destination_type") == apiwrite.ModelOf("swarm_docker").Class {
		table = "swarm_dockers"
	}
	return id, u.Tx.QueryRowContext(u.Ctx, "SELECT (SELECT s.id FROM "+table+" d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.id=$1)", d.application.Raw("destination_id")).Scan(&id)
}

func (d *deployment) quietly(what string, step func()) {
	if e := attempt(step); e != nil {
		log.Printf("deploy: %s of deployment %d failed", what, d.id)
	}
}

// forgetStaleImageOverrides is DeploymentImageScan::forgetStaleComposeImageOverrides(). A later Compose file that names
// an old image again must not turn its override on.
func (d *deployment) forgetStaleImageOverrides() {
	stored, _ := d.application.Get("docker_compose_image_overrides").(*apiwrite.Map)
	if d.pullRequest != 0 || stored == nil || stored.Len() == 0 {
		return
	}
	document, err := compose.ParseDocument(d.application.Text("docker_compose_raw"))
	parsed, _ := document.(*php.Array)
	if err != nil || parsed == nil || parsed.Array("services") == nil {
		return
	}
	active := activeOverrides(stored, parsed.Array("services"))
	if active.Len() == stored.Len() {
		return
	}
	d.quietly("the cleanup of the image overrides", func() {
		var value any
		if active.Len() > 0 {
			raw, err := apiwrite.Encode(active)
			d.check(err)
			value = string(raw)
		}
		_, err := d.DB.ExecContext(d.ctx, "UPDATE applications SET docker_compose_image_overrides=$2,updated_at=$3 WHERE id=$1", d.application.ID(), value, stamp(d.Now()))
		d.check(err)
		d.application.SetRaw("docker_compose_image_overrides", value)
	})
}

// activeOverrides keeps the overrides whose old image the Compose file still names.
func activeOverrides(stored *apiwrite.Map, services *php.Array) *apiwrite.Map {
	active := apiwrite.M()
	for _, name := range stored.Keys() {
		override, _ := stored.Get(name).(*apiwrite.Map)
		service := services.Array(name)
		if override == nil || service == nil {
			continue
		}
		image, named := service.Get("image").(string)
		from, ok := override.Get("from").(string)
		to, ok2 := override.Get("to").(string)
		if named && ok && ok2 && phpvalue.Trim(from) == phpvalue.Trim(image) {
			active.Set(name, apiwrite.M("from", from, "to", to))
		}
	}
	return active
}

// rememberDockerfileBaseImage is DeploymentImageScan::rememberDockerfileBaseImage().
func (d *deployment) rememberDockerfileBaseImage() {
	d.baseImage = ""
	if d.buildPack != "dockerfile" || !d.scansOn(d.server) && !d.scansOn(d.mainServer) {
		return
	}
	dockerfile := d.application.Text("dockerfile")
	if php.Blank(dockerfile) {
		dockerfile = d.saved["dockerfile_from_repo"]
	}
	d.baseImage = apivulnerabilities.BaseImage(dockerfile, d.application.Text("dockerfile_target_build"))
}

// scansOn is ImageScanPolicyResolver::offState() === null.
func (d *deployment) scansOn(on *host) bool {
	return yes(on.settings, "is_image_scan_enabled") && yes(d.setting, "is_image_scan_enabled")
}

// linkReusedScans is DeploymentImageScan::linkReusedScans(). Only the scan gate reuses scans, and PHP runs it.
func (d *deployment) linkReusedScans() {}

// dispatchScanAfterStart is DeploymentImageScan::dispatchScanAfterStart().
func (d *deployment) dispatchScanAfterStart() {
	if (d.skipBuild || d.isAdditionalServer) && !d.rollback || !d.scansOn(d.mainServer) {
		return
	}
	d.quietly("the image scan", func() {
		var images []string
		if d.buildPack == "dockercompose" {
			images = d.startedImages()
		} else if d.productionImageName != "" {
			images = []string{d.productionImageName}
		}
		if len(images) == 0 {
			return
		}
		var base any
		if d.baseImage != "" {
			base = d.baseImage
		}
		d.dispatch(handoff.Job{Class: `App\Jobs\ScanResourceImagesJob`, Args: handoff.Args{
			"resource": handoff.Model("Application", d.application.ID()), "deploymentQueueId": d.id, "imageRefs": images, "retryWhenImageMissing": false, "baseImageRef": base,
		}})
	})
}

// startedImages gives the images of the generated Compose file.
func (d *deployment) startedImages() (images []string) {
	document, err := compose.ParseDocument(d.generatedCompose)
	d.check(err)
	parsed, _ := document.(*php.Array)
	if parsed == nil || parsed.Array("services") == nil {
		return nil
	}
	for _, value := range parsed.Array("services").Values() {
		if service, ok := value.(*php.Array); ok {
			if image, ok := service.Get("image").(string); ok && phpvalue.Trim(image) != "" {
				images = append(images, image)
			}
		}
	}
	d.tx(func(u *apiwrite.Unit) (err error) {
		images, err = application.ResolveImages(u, d.application, d.pullRequest != 0, images)
		return err
	})
	return images
}

// refreshSecurity is DeploymentImageScan::refreshSecurity(). A new deployment can change what the scans of the
// application mean, for example when it runs another image.
func (d *deployment) refreshSecurity() {
	if d.pullRequest != 0 {
		return
	}
	d.quietly("the security summary", func() {
		d.tx(func(u *apiwrite.Unit) error {
			return apivulnerabilities.RefreshApplication(u, d.team, d.application.UUID())
		})
	})
}

// syncMaintenancePage is Application::syncMaintenancePage().
func (d *deployment) syncMaintenancePage() {
	d.check(proxy.SyncApplicationMaintenance(d.ctx, d.env, d.application.ID()))
}
