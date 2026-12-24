package deploy

import (
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/deployqueue"
	"app/internal/dockerconf"
	"app/internal/imagescan"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
)

const (
	gateLockWait = 2 * time.Minute // ScanImage::GATE_LOCK_WAIT_SECONDS
	oldImage     = "Rollback to an image that ran before. The image scan does not block it."
)

// gateState holds the fields of DeploymentImageScan, the image scan steps of a deployment.
type gateState struct {
	gateSettled   bool // The gate decided for the whole deployment.
	gateRank      int  // The rank of the stored result, and 1 more. A Compose deployment keeps the worst one.
	scannedImages map[string]bool
	checkedImages map[string]bool // Compose images that the gate found on the server.
	reusedScans   []int64         // Stored scans that join this deployment when it finishes.
	pinnedImage   string          // The digest that the start uses instead of the tag, "" without one.
	startPinned   bool            // The scanned build has the tag now, so no pull can replace it.
}

type inspectedImage struct{ id, digest string }

// applyStartPin is applyStartPin(). It pulls the build that Coolify scanned for a security update.
func (d *deployment) applyStartPin() {
	if d.buildPack != "dockerimage" || d.pullRequest != 0 || d.rollback {
		return
	}
	commands := dockerconf.PullCommands(d.takeStartPins(), dockerconf.DockerConfigPrefix(d.server.Server), d.productionImageName)
	if len(commands) == 0 {
		return
	}
	d.line("%s", "Pulling the scanned build of "+d.productionImageName+".")
	d.runHidden(commands)
	d.startPinned = true
}

// applyComposeStartPins is applyComposeStartPins(). It runs after the pull, so that the scanned builds keep the tags.
func (d *deployment) applyComposeStartPins() {
	if d.pullRequest != 0 || php.Truthy(d.composeBuildCommand) {
		return
	}
	commands := dockerconf.PullAllCommands(d.takeStartPins(), dockerconf.DockerConfigPrefix(d.server.Server))
	if len(commands) == 0 {
		return
	}
	d.line("Pulling the scanned builds of the security update.")
	d.runHidden(commands)
}

func (d *deployment) takeStartPins() []dockerconf.Pin {
	pins, err := dockerconf.TakePinsOn(d.ctx, d.env.Cache, d.application.Model.Class, d.application.ID(), d.server.ID)
	d.check(err)
	return pins
}

func (d *deployment) runHidden(texts []string) {
	commands := make([]command, len(texts))
	for i, text := range texts {
		commands[i] = command{text: text, hidden: true}
	}
	d.run(commands...)
}

// gateRules are the rules of the application, nil when no rule can stop the deployment. A server without scans still has
// them: the scan cannot run there, and the rule for that decides.
func (d *deployment) gateRules() *apivulnerabilities.GateRules {
	if !yes(d.setting, "is_image_scan_enabled") {
		return nil
	}
	var rules apivulnerabilities.GateRules
	d.tx(func(u *apiwrite.Unit) error {
		server, err := d.destinationServer(u)
		if err == nil {
			rules, err = apivulnerabilities.LoadGateRules(u, d.application.ID(), d.team, server)
		}
		return err
	})
	if rules.Mode == "off" {
		return nil
	}
	return &rules
}

// checkGate is checkGate(). It stops the start of an image with security problems.
func (d *deployment) checkGate(ref string) {
	rules := d.gateRules()
	if d.gateSettled || rules == nil {
		return
	}
	d.checkForCancellation()
	if d.settleGate() {
		d.pinBypassedImage()
		return
	}
	var failedPull *exception
	if d.buildPack == "dockerimage" && !d.startPinned {
		d.line("%s", "Pulling image ("+ref+") to scan it before the start.")
		failedPull = attempt(func() {
			d.runHidden([]string{dockerconf.DockerConfigPrefix(d.server.Server) + "docker pull " + remote.Quote(ref)})
		})
		if failedPull != nil && failedPull.class != deploymentException {
			throw(failedPull)
		}
	}
	image, found := d.inspectForScan(ref)
	if failedPull != nil {
		if !found {
			throw(failedPull)
		}
		d.warn("%s", "Could not pull the image ("+ref+") from the registry. Scanning the image that is already on the server.")
	}
	id := d.application.ID()
	if found && d.rollback {
		var ran bool
		d.tx(func(u *apiwrite.Unit) (err error) {
			ran, err = apivulnerabilities.RanBefore(u, id, image.id)
			return err
		})
		if ran {
			d.line(oldImage)
			return
		}
	}
	if found {
		if d.checkedImages == nil {
			d.checkedImages = map[string]bool{}
		}
		d.checkedImages[ref] = true
		d.pinScannedImage(image.digest)
	}
	check := apivulnerabilities.GateCheck{Application: id, Rules: *rules}
	if check.Error, check.Context = d.errorBeforeScan(); check.Error != "" {
		d.gateSettled = true
		d.applyGate(check, "", inspectedImage{})
		return
	}
	var reused int64
	d.tx(func(u *apiwrite.Unit) (err error) {
		if check.Baseline, err = apivulnerabilities.LoadBaseline(u, id, d.id, ref, image.id, d.buildPack == "dockercompose"); err == nil && found {
			reused, err = apivulnerabilities.CompletedScan(u, id, image.id)
		}
		return err
	})
	if check.Scan = reused; reused == 0 {
		result, err := d.scanForGate(ref)
		if err != nil {
			var thrown *exception
			if errors.As(err, &thrown) || d.ctx.Err() != nil {
				d.throw(err)
			}
			// It is a scan that could not run, so the rule for that decides.
			log.Printf("deploy: the image scan of deployment %d failed: %v", d.id, err)
			result.Code = "unknown"
		} else if image.id == "" && result.Scan > 0 {
			d.check(d.DB.QueryRowContext(d.ctx, "SELECT COALESCE(image_id,'') FROM image_scans WHERE id=$1", result.Scan).Scan(&image.id))
		}
		check.Scan, check.Error, check.Context = result.Scan, result.Code, result.Details
	}
	if check.Scan > 0 {
		d.quietly("the version check", func() {
			images, err := d.scanner()
			d.check(err)
			d.check(images.CheckVersions(d.ctx, check.Scan))
		})
	}
	d.applyGate(check, ref, image)
	if reused > 0 {
		d.reusedScans = append(d.reusedScans, reused)
	}
}

func (d *deployment) scanner() (*imagescan.Images, error) {
	server, err := serverstate.Load(d.ctx, d.DB, d.server.ID)
	if err != nil {
		return nil, err
	}
	scanner, err := imagescan.New(d.ctx, d.DB, server, d.Instance.Root)
	if err != nil {
		return nil, err
	}
	scanner.Run, scanner.Cache, scanner.Now = d.Remote, d.env.Cache, d.Now
	return &imagescan.Images{Scanner: scanner, DB: d.DB, Write: d.Write, Values: d.env.Cache, Queue: d.Queue, Report: func(err error) {
		log.Printf("deploy: after the image scan of deployment %d: %v", d.id, err)
	}}, nil
}

// scanForGate is scanWhenLockFree(). Another scan is no error. Background scans do not start while the gate waits, and the
// gate looks for a cancel between its waits. Only at the end the busy lock is a scan that cannot run.
func (d *deployment) scanForGate(ref string) (imagescan.Result, error) {
	images, err := d.scanner()
	if err != nil {
		return imagescan.Result{}, err
	}
	var owner *apivulnerabilities.Owner
	if err := d.Write.InTx(d.ctx, func(u *apiwrite.Unit) (err error) {
		owner, err = apivulnerabilities.LoadOwner(u, "Application", d.application.ID())
		return err
	}); err != nil {
		return imagescan.Result{}, err
	}
	if owner == nil {
		return imagescan.Result{}, errors.New("the application of the image scan does not exist")
	}
	limit, _ := d.ctx.Deadline()
	deadline := time.Now().Add(max(gateLockWait, min(images.LockTime(), time.Until(limit)-images.GateReserve())))
	told := false
	for {
		left := time.Until(deadline)
		wait := max(time.Second, min(gateLockWait, left))
		last := wait >= left
		result, err := images.Scan(d.ctx, imagescan.Request{Target: imagescan.Target{Owner: owner, Ref: ref}, Deployment: &d.id, BaseImage: d.baseImage, NoVersions: true, Wait: wait, Retries: !last})
		if err != nil || last || result.Scan > 0 || result.Code != "lock_busy" {
			return result, err
		}
		if !told {
			told = true
			d.line("Another image scan is running on %s. Waiting up to %d more minutes for it to finish.", d.server.Name, int(math.Ceil(time.Until(deadline).Minutes())))
		}
		d.checkForCancellation()
	}
}

// checkComposeGate is checkComposeGate(). It checks every image before the running containers stop, and keeps Compose from
// pulling another image for a checked service.
func (d *deployment) checkComposeGate() {
	rules := d.gateRules()
	if rules == nil {
		return
	}
	check := apivulnerabilities.GateCheck{Application: d.application.ID(), Rules: *rules}
	if d.usesCustomComposeCommand() {
		// The command can use other images than the ones in the Compose file.
		if !d.gateSettled && !d.settleGate() {
			d.gateSettled = true
			check.Error, check.Context = d.errorBeforeScan()
			d.applyGate(check, "", inspectedImage{})
		}
		return
	}
	file, images := d.composeImages()
	done := map[string]bool{}
	for _, one := range images {
		if !done[one.ref] {
			done[one.ref] = true
			d.checkGate(one.ref)
		}
	}
	if !d.gateSettled && composeServices(file).Len() > len(images) {
		// A service without an image, or with a variable that Coolify cannot resolve.
		d.gateSettled = true
		check.Error = "unknown"
		d.applyGate(check, "", inspectedImage{})
	}
	if len(d.checkedImages) == 0 || d.rawCompose() {
		return
	}
	for _, one := range images {
		if d.checkedImages[one.ref] {
			composeServices(file).Array(one.service).Set("pull_policy", "never")
		}
	}
	d.generatedCompose = yaml.Dump(file, yaml.Options{Inline: 10, Indent: 4})
	d.writeInHelper(d.workdir+d.composeLocation, d.generatedCompose)
}

type serviceImage struct{ service, ref string }

// composeImages gives the generated Compose file and the image of each service, without the ones that Coolify cannot
// resolve.
func (d *deployment) composeImages() (file *php.Array, images []serviceImage) {
	document, err := compose.ParseDocument(d.generatedCompose)
	d.check(err)
	if file, _ = document.(*php.Array); file == nil {
		return php.NewArray(), nil
	}
	services := composeServices(file)
	for _, name := range services.StringKeys() {
		image, _ := services.Array(name).Get("image").(string)
		if phpvalue.Trim(image) == "" {
			continue
		}
		d.tx(func(u *apiwrite.Unit) error {
			resolved, err := application.ResolveImages(u, d.application, d.pullRequest != 0, []string{image})
			for _, ref := range resolved {
				images = append(images, serviceImage{name, ref})
			}
			return err
		})
	}
	return file, images
}

func (d *deployment) usesCustomComposeCommand() bool {
	return filled(d.composeStartCommand) || filled(d.composeBuildCommand)
}

// errorBeforeScan is why no scan can run: scans are off where the image is, or a custom Compose command.
func (d *deployment) errorBeforeScan() (code string, details *apiwrite.Map) {
	on, name, code := d.server.ID, d.server.Name, "scanning_off"
	if d.useBuildServer && d.buildServer != nil && d.server.ID == d.buildServer.ID {
		code = "build_server_off"
	} else {
		d.tx(func(u *apiwrite.Unit) error {
			server, err := d.destinationServer(u)
			if err == nil && server != nil {
				on = *server
				err = u.Tx.QueryRowContext(u.Ctx, "SELECT name FROM servers WHERE id=$1", on).Scan(&name)
			}
			return err
		})
	}
	enabled, err := imagescan.Enabled(d.ctx, d.DB, on)
	d.check(err)
	switch {
	case !enabled:
		return code, apiwrite.M("server", name)
	case d.usesCustomComposeCommand():
		return "custom_command", apiwrite.M("server", d.server.Name)
	}
	return "", nil
}

// settleGate is settleGateForDeployment(): what needs no image, as a user who deploys anyway, and a rollback to a commit
// that ran before. The tag of an image alone does not count, because a blocked image has one too.
func (d *deployment) settleGate() bool {
	if user := d.gateBypassedBy(); user != 0 {
		d.gateSettled = true
		d.logGateBypass(user)
		return true
	}
	if !d.rollback || php.Blank(d.commit) || d.commit == "HEAD" {
		return false
	}
	var ran bool
	d.check(d.DB.QueryRowContext(d.ctx, "SELECT EXISTS(SELECT 1 FROM application_deployment_queues WHERE application_id=$1 AND status='finished' AND commit=$2 AND pull_request_id=$3)",
		fmt.Sprint(d.application.ID()), d.commit, d.pullRequest).Scan(&ran))
	if ran {
		d.gateSettled = true
		d.line(oldImage)
	}
	return ran
}

func (d *deployment) gateBypassedBy() int64 {
	var user *int64
	d.check(d.DB.QueryRowContext(d.ctx, `SELECT COALESCE(q.scan_gate_bypassed_by,
 (SELECT p.scan_gate_bypassed_by FROM application_deployment_queues p WHERE p.deployment_uuid=q.parent_deployment_uuid AND p.application_id=q.application_id ORDER BY p.id LIMIT 1))
 FROM application_deployment_queues q WHERE q.id=$1`, d.id).Scan(&user))
	if user == nil {
		return 0
	}
	return *user
}

func (d *deployment) logGateBypass(user int64) {
	var id, name, email any
	var list []*apiwrite.Record
	d.tx(func(u *apiwrite.Unit) (err error) {
		list, err = u.List("user", "id", "id=$1", user)
		return err
	})
	shown := "a deleted user"
	if len(list) > 0 {
		id, name, email = user, list[0].Raw("name"), list[0].Raw("email")
		shown = list[0].Text("name")
	}
	d.warn("%s", "Deploy anyway by "+shown+".")
	d.tx(func(u *apiwrite.Unit) error {
		return u.Audit("ui.application.image_scan_gate_bypassed", apiwrite.M("team_id", d.team, "application_uuid", d.application.UUID(), "deployment_uuid", d.uuid,
			"user_id", user, "actor_id", id, "actor_name", name, "actor_email", email))
	})
}

// pinBypassedImage starts the Docker image that was blocked, not a newer image behind the same tag.
func (d *deployment) pinBypassedImage() {
	if d.buildPack != "dockerimage" || d.gateBypassedBy() == 0 {
		return
	}
	var blocked *string
	d.check(d.DB.QueryRowContext(d.ctx, `SELECT COALESCE(CASE WHEN jsonb_typeof(q.scan_gate_result->'repo_digest')='string' THEN q.scan_gate_result->>'repo_digest' END,
 (SELECT CASE WHEN jsonb_typeof(p.scan_gate_result->'repo_digest')='string' THEN p.scan_gate_result->>'repo_digest' END
  FROM application_deployment_queues p WHERE p.deployment_uuid=q.parent_deployment_uuid AND p.application_id=q.application_id ORDER BY p.id LIMIT 1))
 FROM application_deployment_queues q WHERE q.id=$1`, d.id).Scan(&blocked))
	if blocked == nil {
		return
	}
	pinned, err := apivulnerabilities.ParseImage(*blocked)
	configured, err2 := apivulnerabilities.ParseImage(d.productionImageName)
	if err != nil || err2 != nil || pinned.Digest == "" || pinned.Name != configured.Name || !d.pinImage(pinned.String()) {
		return
	}
	d.line("%s", "Image scan: the deployment starts the blocked image "+pinned.String()+".")
}

// pinScannedImage starts the scanned image where the start can pull another one: a Docker image, an image of a build
// server, or a Swarm service.
func (d *deployment) pinScannedImage(digest string) {
	if digest == "" || d.buildPack == "dockercompose" || d.buildPack != "dockerimage" && !d.useBuildServer && !d.mainServer.swarm() || !d.pinImage(digest) {
		return
	}
	d.line("%s", "Image scan: the deployment starts "+digest+".")
}

// pinImage sets the image of the application in the Compose file. It is false when the file has no such service.
func (d *deployment) pinImage(image string) bool {
	document, err := compose.ParseDocument(d.generatedCompose)
	d.check(err)
	file, _ := document.(*php.Array)
	if file == nil || composeServices(file).Array(d.containerName) == nil {
		return false
	}
	composeServices(file).Array(d.containerName).Set("image", image)
	d.generatedCompose = yaml.Dump(file, yaml.Options{Inline: 10, Indent: 4})
	d.pinnedImage = image
	return true
}

// inspectForScan gives the ID and the registry digest of an image on the server. An image that was built there has no
// digest.
func (d *deployment) inspectForScan(ref string) (image inspectedImage, found bool) {
	wanted, err := apivulnerabilities.ParseImage(ref)
	if err != nil {
		return image, false
	}
	d.run(command{text: "docker image inspect --format " + remote.Quote("{{.Id}} {{range .RepoDigests}}{{.}} {{end}}") + " " + remote.Quote(ref) + " 2>/dev/null", hidden: true, ignoreErrors: true, save: "image_scan_inspect", replace: true})
	parts := strings.Fields(d.saved["image_scan_inspect"])
	if len(parts) == 0 || !apivulnerabilities.ValidDigest(parts[0]) {
		return image, false
	}
	image.id = parts[0]
	for _, part := range parts[1:] {
		if digest, err := apivulnerabilities.ParseImage(part); err == nil && digest.Digest != "" && digest.Name == wanted.Name {
			image.digest = digest.String()
			break
		}
	}
	return image, true
}

// applyGate is applyGate(): it stores and logs the result of an image, and stops the deployment when the gate blocks it.
// ref is empty when no image was checked.
func (d *deployment) applyGate(check apivulnerabilities.GateCheck, ref string, image inspectedImage) {
	var result apivulnerabilities.GateResult
	d.tx(func(u *apiwrite.Unit) (err error) {
		result, err = apivulnerabilities.CheckGate(u, check)
		return err
	})
	if rank := result.Rank() + 1; rank >= d.gateRank {
		d.gateRank = rank
		if image.digest != "" {
			result.Stored.Set("repo_digest", image.digest) // To start this image when a user deploys it anyway.
		}
		if image.id != "" {
			result.Stored.Set("image_id", image.id)
		}
		d.updateRow("scan_gate_result", result.Stored)
	}
	if result.Ran && ref != "" {
		if d.scannedImages == nil {
			d.scannedImages = map[string]bool{}
		}
		d.scannedImages[ref] = true
	}
	for n, line := range result.Log {
		d.entry(deployqueue.Entry{Text: line, Error: result.Blocked || result.Error != "" || n > 0})
	}
	if result.Blocked {
		throw(loggedFailure(result.Headline))
	}
}

// linkReusedScans is linkReusedScans(). The scans stay with the deployment that ran them until this one is finished.
func (d *deployment) linkReusedScans() {
	if d.pullRequest != 0 || len(d.reusedScans) == 0 || d.status() != deployqueue.Finished {
		return
	}
	d.quietly("the link of the image scans", func() {
		_, err := d.DB.ExecContext(d.ctx, `UPDATE image_scans SET deployment_queue_id=$1,updated_at=$2 WHERE resource_type='App\Models\Application' AND resource_id=$3 AND id=ANY($4) AND deployment_queue_id IS DISTINCT FROM $1`,
			d.id, stamp(d.Now()), d.application.ID(), d.reusedScans)
		d.check(err)
		d.reusedScans = nil
	})
}
