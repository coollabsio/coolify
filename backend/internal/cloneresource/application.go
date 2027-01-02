package cloneresource

import (
	"encoding/base64"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/resourcestatus"
	"app/models"
)

// Application is clone_application(). The previews stay with the source.
func Application(u *apiwrite.Unit, r Request) (*apiwrite.Record, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	source, target := r.Source, r.Destination
	if err := refuseUnrestartableSource(u, r); err != nil {
		return nil, err
	}
	if !r.VolumesChecked {
		volumes, err := Volumes(u, source)
		if err != nil {
			return nil, err
		}
		// The controller of the API checked the volumes already. PHP checks them again here.
		if err := EnsureVolumes(u, volumes, r.From, target.Server); err != nil {
			return nil, err
		}
	}
	settings, err := u.List("application_setting", "id", "application_id=$1", source.ID())
	if err != nil {
		return nil, err
	}
	plan := deployqueue.BuildPlan{
		Pack: source.Text("build_pack"), Image: source.Text("docker_registry_image_name"), Servers: []int64{target.Server.ID},
		BuildServer: len(settings) > 0 && apiwrite.Bool(settings[0].Raw("is_build_server_enabled")),
	}
	if err := deployqueue.AuthorizeBuildPlan(u, u.Principal(), source.Raw("environment_id"), deployqueue.BuildPlan{}, plan); err != nil {
		return nil, err
	}
	server, err := application.LoadServer(u, target.Server.ID)
	if err != nil {
		return nil, err
	}
	labels := server.ProxyType != "NONE" && len(settings) > 0 && apiwrite.Bool(settings[0].Raw("is_container_label_readonly_enabled"))

	if r.Name == "" {
		r.Name = "clone-of-" + phpvalue.Shorten(source.Text("name"), 20) + "-" + uuid
	}
	values := apiwrite.M("uuid", uuid, "name", r.Name, "fqdn", source.Raw("fqdn"), "status", "exited",
		"destination_id", target.ID(), "destination_type", target.Model.Class)
	// The services of a Docker Compose application have the domains.
	if labels && source.Raw("build_pack") != "dockercompose" {
		values.Set("fqdn", server.GenerateURL(uuid))
	}
	if apiwrite.Bool(source.Raw("is_archive_source")) {
		values.Set("git_commit_sha", "HEAD")
	}
	c := &copier{Unit: u, Request: r, clone: u.Replicate(source, "docker_compose", "config_key",
		"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea")}
	if err := c.clone.Fill(c.place(values)); err != nil {
		return nil, err
	}
	variables, err := c.children("environment_variable", "resourceable", source, "id")
	if err != nil {
		return nil, err
	}
	if err := c.authorizeReferences(variables); err != nil {
		return nil, err
	}
	if err := c.Save(c.clone); err != nil {
		return nil, err
	}
	if labels {
		text, err := application.Join(u, c.clone, settings[0], target.Record, server).Labels()
		if err != nil {
			return c.clone, err
		}
		if err := c.save(c.clone, apiwrite.M("custom_labels", base64.StdEncoding.EncodeToString([]byte(text)))); err != nil {
			return c.clone, err
		}
	}
	if err := c.settings(settings); err != nil {
		return c.clone, err
	}
	if err := c.tags(); err != nil {
		return c.clone, err
	}
	if err := c.tasks("application_id"); err != nil {
		return c.clone, err
	}
	if err := c.volumes(source, c.clone, func(name string) string {
		if strings.HasPrefix(name, source.UUID()) {
			return strings.ReplaceAll(name, source.UUID(), uuid)
		}
		return uuid + "-" + name[strings.LastIndexByte(name, '-')+1:]
	}); err != nil {
		return c.clone, err
	}
	if r.From != nil && len(c.copies) > 0 {
		app, err := models.Of[models.Application](source)
		if err != nil {
			return c.clone, err
		}
		configuration, err := deployqueue.QueuedConfiguration(u, app, r.From.ID)
		if err != nil {
			return c.clone, err
		}
		Transfer(u, source, r.From, target.Server, c.copies, nil, configuration)
	}
	if err := c.files(source, c.clone); err != nil {
		return c.clone, err
	}
	if err := c.applicationVariables(variables); err != nil {
		return c.clone, err
	}
	return c.clone, c.dnsRecords()
}

// refuseUnrestartableSource refuses a clone before it writes rows when the copy stops a running application and its
// restart after the copy would be refused.
func refuseUnrestartableSource(u *apiwrite.Unit, r Request) error {
	if !r.CopyData || r.From == nil {
		return nil
	}
	volumes, err := Volumes(u, r.Source)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(volumes, func(v *models.LocalPersistentVolume) bool { return !v.IsExternal }) {
		return nil
	}
	var status string
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT coalesce(status,'') FROM applications WHERE id=$1", r.Source.ID()).Scan(&status); err != nil {
		return err
	}
	others, err := apiwrite.Column[string](u.Ctx, u.Tx, "SELECT coalesce(status,'') FROM additional_destinations WHERE application_id=$1 ORDER BY id", r.Source.ID())
	if err != nil {
		return err
	}
	status = resourcestatus.DestinationStatus(status, others)
	if status == "" || strings.HasPrefix(status, "exited") {
		return nil
	}
	app, err := models.Of[models.Application](r.Source)
	if err != nil {
		return err
	}
	missing, err := deployqueue.CheckImage(u, app, r.From.ID, 0)
	if err != nil || missing == nil {
		return err
	}
	return missing
}

// settings replaces the settings that the clone got from its created event.
func (c *copier) settings(source []*apiwrite.Record) error {
	if _, err := models.DeleteWhere[models.ApplicationSetting](c.Ctx, "application_id=$1", c.clone.ID()); err != nil || len(source) == 0 {
		return err
	}
	values := apiwrite.M("application_id", c.clone.ID())
	// A deployment removes the container with the custom name, so the clone keeps only a name that is free.
	for _, field := range []string{"custom_internal_name", "custom_container_name_prefix"} {
		if apiwrite.Blank(source[0].Raw(field)) {
			continue
		}
		used, err := application.NameInUse(c.Unit, source[0].Text(field), c.Destination.Server.ID, c.clone.ID())
		if err != nil {
			return err
		}
		if used {
			values.Set(field, nil)
		}
	}
	return c.save(c.Replicate(source[0]), values)
}

// authorizeReferences checks the shared variables of the source against the place of the clone, before anything is saved.
// applicationVariables copies the variables without their model events, so it cannot check them.
func (c *copier) authorizeReferences(variables []*apiwrite.Record) error {
	owner, err := envvars.OwnerOf(c.Unit, c.clone)
	if err != nil {
		return err
	}
	for _, preview := range []bool{false, true} {
		for _, variable := range variables {
			if apiwrite.Bool(variable.Raw("is_preview")) != preview {
				continue
			}
			value, err := envvars.RecordValue(c.Unit, variable)
			if err != nil {
				return err
			}
			if err := owner.AuthorizeReferences("", phpvalue.OrEmpty(value), "value", envvars.AllowWithoutUser); err != nil {
				return err
			}
		}
	}
	return nil
}

// applicationVariables copies the variables without their model events, which would copy each one to the previews.
func (c *copier) applicationVariables(list []*apiwrite.Record) error {
	class := c.clone.Model.Class
	if _, err := c.Tx.ExecContext(c.Ctx, `DELETE FROM environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2
 AND key IN (SELECT key FROM environment_variables WHERE resourceable_type=$1 AND resourceable_id=$3)`, class, c.clone.ID(), c.Source.ID()); err != nil {
		return err
	}
	for _, preview := range []bool{false, true} {
		if preview {
			if err := c.secretLinks(); err != nil {
				return err
			}
		}
		for _, variable := range list {
			if apiwrite.Bool(variable.Raw("is_preview")) != preview {
				continue
			}
			copied := c.Replicate(variable, "config_meta")
			if err := copied.Fill(apiwrite.M("resourceable_id", c.clone.ID(), "resourceable_type", class)); err != nil {
				return err
			}
			if err := c.SaveQuietly(copied); err != nil {
				return err
			}
		}
	}
	return nil
}
