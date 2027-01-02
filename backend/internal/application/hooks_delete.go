package application

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/sqltext"
)

var directoryName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func init() {
	apiwrite.RegisterHook("application", "forceDeleting", func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if err := app.Set("fqdn", nil); err != nil {
			return err
		}
		if err := u.Save(app); err != nil {
			return err
		}
		// The uuid is the name of a directory below the storage of Coolify.
		if uuid := app.UUID(); directoryName.MatchString(uuid) {
			u.AfterCommit(func(context.Context) error {
				return os.RemoveAll(filepath.Join(remote.ConfigFromEnv().StorageDir, "app/applications", uuid, "static-archives"))
			})
		}
		if err := DeleteTasks(u, "application_id=$1", app.ID()); err != nil {
			return err
		}
		for _, query := range []sqltext.SQL{
			"DELETE FROM application_settings WHERE application_id=$1",
			"DELETE FROM application_deployment_queues WHERE application_id=$1::bigint::text",
		} {
			if _, err := u.Tx.ExecContext(u.Ctx, query, app.ID()); err != nil {
				return err
			}
		}
		for table, relation := range map[string]string{"local_persistent_volumes": "resource", "environment_variables": "resourceable", "secret_manager_links": "resourceable", "taggables": "taggable"} {
			if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+sqltext.Name(table)+" WHERE "+sqltext.Name(relation)+"_type=$1 AND "+sqltext.Name(relation)+"_id=$2", app.Model.Class, app.ID()); err != nil {
				return err
			}
		}
		_, err := u.Tx.ExecContext(u.Ctx, "UPDATE application_previews SET deleted_at=$2::timestamp,updated_at=$2::timestamp WHERE application_id=$1 AND deleted_at IS NULL",
			app.ID(), u.Now().Format(time.DateTime))
		return err
	})
}
