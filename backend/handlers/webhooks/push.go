package webhooks

import (
	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/gitevents"
	"app/internal/phpvalue"
	"app/models"
)

// pushReplyStyle selects the reply of a manual push for a provider.
type pushReplyStyle struct {
	skippedApplication, successApplication bool
}

// manualPushReply deploys the push of one application and records the reply.
func (d *delivery) manualPushReply(app *models.Application, push pushEvent, provider, name string, reply pushReplyStyle) error {
	uuid, result, err := d.manualPush(app, push)
	if err != nil || uuid == "" {
		return err
	}
	if result.Status == deployqueue.StatusSkipped {
		if reply.skippedApplication {
			d.reply("application", app.Name, "status", "skipped", "message", result.Message)
		} else {
			d.named(app, "skipped", result.Message)
		}
		return nil
	}
	if err := d.audited(provider, "manual", app, uuid, push.commit, "repository", name); err != nil {
		return err
	}
	if !reply.successApplication {
		d.named(app, "success", "Deployment queued.")
		return nil
	}
	d.reply("application", app.Name, "status", "success", "message", "Deployment queued.",
		"application_uuid", app.UUID, "application_name", app.Name, "deployment_uuid", phpvalue.OrNil(result.UUID))
	return nil
}

// pushEvent is a push of one branch.
type pushEvent struct {
	branch, commit string
	files          []string
	known          bool // The payload lists the changed files.
	skip           bool
}

func (p *pushEvent) read(body payload) (err error) {
	if p.commit, err = body.commit("after"); err != nil {
		return err
	}
	p.files, p.known = body.changedFiles()
	p.skip = gitevents.SkipsDeploy(commitMessages(body.get("commits")))
	return nil
}

// deployNamed queues a push deployment and also returns the UUID that PHP
// generated before it called queue_application_deployment().
func (d *delivery) deployNamed(app *models.Application, commit string) (string, deployqueue.Result, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return "", deployqueue.Result{}, err
	}
	result, err := d.queue(deployqueue.Request{Application: app, UUID: uuid, Commit: commit})
	return uuid, result, err
}

// manualPush deploys one application of a signed push. The UUID is "" when watch
// paths or a skip marker stopped the deployment; the reply is then already set.
func (d *delivery) manualPush(app *models.Application, push pushEvent) (string, deployqueue.Result, error) {
	watched, err := d.watched(app, push.files, push.known)
	if err != nil {
		return "", deployqueue.Result{}, err
	}
	if !watched {
		d.reply("status", "failed", "message", "Changed files do not match watch paths. Ignoring deployment.",
			"application_uuid", app.UUID, "application_name", app.Name, "details", watchDetails(app, push.files))
		return "", deployqueue.Result{}, nil
	}
	if push.skip {
		d.reply("application", app.Name, "status", "skipped", "message", "All commits contain [skip cd] or [skip ci]. Skipping deployment.",
			"application_uuid", app.UUID, "application_name", app.Name)
		return "", deployqueue.Result{}, nil
	}
	return d.deployNamed(app, orHead(push.commit))
}

// manualPreview deploys the preview of a signed GitLab, Gitea or Forgejo event.
func (d *delivery) manualPreview(t *target, r request, skipped, queued, disabled string) error {
	reply := func(status, message string) {
		d.reply("application", t.app.Name, "status", status, "message", message)
	}
	switch {
	case !t.previews:
		reply("failed", disabled)
	case !trustedPreview(r.source, r.target, r.webhook, t.publicPRs):
	case r.skip:
		reply("skipped", skipped)
	default:
		result, err := d.deployPreview(t.app, r.PullRequest)
		if err != nil {
			return err
		}
		if result.Status == deployqueue.StatusSkipped {
			reply("skipped", result.Message)
		} else {
			reply("success", queued)
		}
	}
	return nil
}

func (d *delivery) manualClose(app *models.Application, pr int64) error {
	found, err := d.closePreview(app, pr)
	if err != nil {
		return err
	}
	if found {
		d.reply("application", app.Name, "status", "success", "message", "Preview deployment closed.")
	} else {
		d.reply("application", app.Name, "status", "failed", "message", "No preview deployment found.")
	}
	return nil
}
