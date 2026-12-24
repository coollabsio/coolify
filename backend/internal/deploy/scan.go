package deploy

import (
	"cmp"
	"log"
	"slices"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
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
	if d.buildPack == "dockercompose" && apiwrite.Int(d.application.Raw("compose_parsing_version")) != 5 {
		return "the Compose application uses an old parser"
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

// dispatchScanAfterStart is DeploymentImageScan::dispatchScanAfterStart(). The images that the gate scanned need no scan.
func (d *deployment) dispatchScanAfterStart() {
	if (d.skipBuild || d.isAdditionalServer) && !d.rollback || !d.scansOn(d.mainServer) {
		return
	}
	d.quietly("the image scan", func() {
		var images []string
		if d.buildPack == "dockercompose" {
			_, services := d.composeImages()
			for _, one := range services {
				if !d.scannedImages[one.ref] && !slices.Contains(images, one.ref) {
					images = append(images, one.ref)
				}
			}
		} else if d.productionImageName != "" && !d.scannedImages[d.productionImageName] {
			images = []string{cmp.Or(d.pinnedImage, d.productionImageName)}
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
