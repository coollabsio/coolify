package misc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

var (
	dockerName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	missingVolume = regexp.MustCompile(`(?i)\bvolume\b.*\bnot found\b`)
)

const previewClass = `App\Models\ApplicationPreview`

// deletePreview is deleteApplicationPreview(). The steps commit one after the other, as in PHP.
func deletePreview(ctx context.Context, d *live.Deps, id int64) error {
	var application, pullRequest int64
	var trashed bool
	err := d.DB.QueryRowContext(ctx, `SELECT application_id, pull_request_id, deleted_at IS NOT NULL FROM application_previews WHERE id=$1`, id).Scan(&application, &pullRequest, &trashed)
	if errors.Is(err, sql.ErrNoRows) {
		return live.ErrMissingModel
	}
	if err != nil {
		return err
	}
	t, err := loadTarget(ctx, d, "Application", application, nil)
	if err != nil && !errors.Is(err, live.ErrMissingModel) {
		return err
	}
	if t == nil || t.trashed || t.Server == nil {
		return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			e := &eraser{Unit: u}
			e.morphed("local_persistent_volumes", "resource", previewClass, id)
			e.exec(`DELETE FROM application_previews WHERE id=$1`, id)
			return e.err
		})
	}
	if t.app.BuildPack == "dockercompose" {
		var version sql.NullString
		if err := d.DB.QueryRowContext(ctx, `SELECT compose_parsing_version FROM applications WHERE id=$1`, t.ID).Scan(&version); err != nil {
			return err
		}
		if version.String != "5" {
			return live.ErrRunInPHP
		}
	}
	if !trashed {
		err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			e := &eraser{Unit: u}
			e.exec(`UPDATE application_previews SET deleted_at=$2::timestamp, updated_at=$2::timestamp WHERE id=$1`, id, stamp(d))
			e.dns(previewClass, id)
			return e.err
		})
		if err != nil {
			return err
		}
	}
	if err := cancelPreviewDeployments(ctx, d, t, pullRequest); err != nil {
		return err
	}
	if err := stopPreview(ctx, d, t, pullRequest); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		warn("cannot stop the preview containers of application %d", t.ID)
	}
	if pullRequest != 0 {
		if err := removePreviewFiles(ctx, d, t, pullRequest); err != nil {
			return err
		}
	}
	if err := removePreviewVolumes(ctx, d, t, pullRequest); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		e := &eraser{Unit: u}
		e.morphed("local_persistent_volumes", "resource", previewClass, id)
		e.exec(`DELETE FROM application_previews WHERE id=$1`, id)
		e.dns(previewClass, id)
		return e.err
	})
}

func stopPreview(ctx context.Context, d *live.Deps, t *target, pullRequest int64) error {
	if t.Server.IsSwarm() {
		_, err := run(ctx, d, t.Server, false, "docker stack rm "+remote.Quote(t.UUID+"-"+itoa(pullRequest)))
		return err
	}
	containers, err := stopping.Deps{Env: environment(d)}.ApplicationContainers(ctx, t.Server, t.UUID, pullRequest, false)
	if err != nil || len(containers) == 0 {
		return err
	}
	var names []string
	for _, c := range containers {
		names = append(names, strings.ReplaceAll(c.Names, "/", ""))
	}
	list := stopping.QuoteAll(names)
	_, err = run(ctx, d, t.Server, true, stopping.StopCommand(30, list, t.Server.DockerVersion), "docker rm -f "+list)
	return err
}

// removePreviewFiles removes the folder of the preview, the Compose file that older versions wrote to the folder of the
// application, and the file mounts of the preview in that folder.
func removePreviewFiles(ctx context.Context, d *live.Deps, t *target, pullRequest int64) error {
	folder := "/data/coolify/applications/" + t.UUID
	commands := []string{
		"rm -rf " + remote.Quote(withPreview(folder, pullRequest)),
		"rm -f " + remote.Quote(folder+"/"+withPreview("docker-compose", pullRequest)+".yaml"),
	}
	mounts, err := column[string](ctx, d.DB, `SELECT coalesce(fs_path, '') FROM local_file_volumes WHERE resource_type=$1 AND resource_id=$2
 AND NOT coalesce(is_host_file, false) AND coalesce(is_preview_suffix_enabled, true) ORDER BY id`, t.Class, t.ID)
	if err != nil {
		return err
	}
	for _, mount := range mounts {
		if file := withPreview(resolvedPath(mount, folder), pullRequest); strings.HasPrefix(file, folder+"/") {
			commands = append(commands, "rm -rf "+remote.Quote(file))
		}
	}
	_, err = run(ctx, d, t.Server, true, commands...)
	return err
}

// resolvedPath is resolvedFsPath() without the preview suffix.
func resolvedPath(file, folder string) string {
	file = apiwrite.Trim(file)
	if strings.HasPrefix(file, "/") || strings.HasPrefix(file, "~") {
		return file
	}
	file = strings.TrimLeft(strings.TrimPrefix(file, "."), "/")
	if file == "" {
		return folder
	}
	return folder + "/" + file
}

// removePreviewVolumes is the forceDeleting event of ApplicationPreview.
func removePreviewVolumes(ctx context.Context, d *live.Deps, t *target, pullRequest int64) error {
	if t.app.BuildPack == "dockercompose" {
		return removeComposePreview(ctx, d, t, pullRequest)
	}
	names, err := column[string](ctx, d.DB, `SELECT name FROM local_persistent_volumes WHERE resource_type=$1 AND resource_id=$2
 AND trim(coalesce(host_path, ''))='' AND is_preview_suffix_enabled ORDER BY id`, t.Class, t.ID)
	if err != nil {
		return err
	}
	for _, name := range names {
		if _, err := run(ctx, d, t.Server, false, "docker volume rm -f "+remote.Quote(withPreview(name, pullRequest))); err != nil && !missingVolume.MatchString(err.Error()) {
			return err
		}
	}
	return nil
}

func removeComposePreview(ctx context.Context, d *live.Deps, t *target, pullRequest int64) error {
	var volumes *php.Array
	var network sql.NullString
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := model(u, "application", t.ID)
		if err != nil {
			return err
		}
		document, err := composestore.ParseApplication(u, app, compose.ApplicationParse{PullRequest: int(pullRequest)})
		if err != nil {
			return err
		}
		if document != nil {
			volumes = document.Array("volumes")
		}
		return u.Tx.QueryRowContext(ctx, `SELECT coalesce(s.network, w.network) FROM applications a
 LEFT JOIN standalone_dockers s ON s.id=a.destination_id AND a.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=a.destination_id AND a.destination_type='App\Models\SwarmDocker' WHERE a.id=$1`, t.ID).Scan(&network)
	})
	if err != nil {
		return err
	}
	names := previewVolumes(t.UUID, volumes, pullRequest)
	for _, name := range names {
		// Docker does not remove a volume that a container still uses, also with -f.
		if _, err := run(ctx, d, t.Server, true, "docker volume rm -f "+remote.Quote(name)); err != nil {
			return err
		}
	}
	// The Compose parser stores the volumes of a preview on the application.
	if _, err := d.DB.ExecContext(ctx, `DELETE FROM local_persistent_volumes WHERE resource_type=$1 AND resource_id=$2 AND name=ANY($3)`, t.Class, t.ID, names); err != nil {
		return err
	}
	return removePreviewNetwork(ctx, d, t, t.UUID+"-"+itoa(pullRequest), network.String)
}

// previewVolumes is generatedComposeVolumeNames(): the volumes that Coolify named for this pull request.
func previewVolumes(uuid string, volumes *php.Array, pullRequest int64) []string {
	names := []string{}
	if volumes == nil {
		return names
	}
	prefix, suffix := uuid+"_", withPreview("", pullRequest)
	for _, key := range volumes.Keys() {
		name, declaration := php.String(key), volumes.Get(key)
		if compose.IsExternalVolume(declaration) {
			continue
		}
		if array, ok := declaration.(*php.Array); ok && array.Has("name") && array.Get("name") != any(name) {
			continue
		}
		if len(name) > len(prefix+suffix) && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix) && dockerName.MatchString(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// removePreviewNetwork removes the network of a preview when only the proxy still uses it.
func removePreviewNetwork(ctx context.Context, d *live.Deps, t *target, network, destination string) error {
	if !dockerName.MatchString(network) || network == destination {
		return nil
	}
	quoted := remote.Quote(network)
	out, err := run(ctx, d, t.Server, false, "docker network inspect --format '{{json .Containers}}' "+quoted)
	if err != nil {
		return ctx.Err() // The network does not exist, or its state is not known.
	}
	containers := map[string]struct{ Name *string }{}
	if json.Unmarshal([]byte(out), &containers) != nil && out != "[]" {
		return nil
	}
	for _, c := range containers {
		if c.Name == nil || *c.Name != "coolify-proxy" {
			return nil
		}
	}
	for _, command := range []string{"docker network disconnect " + quoted + " coolify-proxy", "docker network rm " + quoted} {
		if _, err := run(ctx, d, t.Server, true, command); err != nil {
			return err
		}
	}
	return nil
}
