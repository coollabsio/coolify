// Package teamrecords has the deletion of a team with everything that belongs to the team itself. Import it where a team
// is deleted: then u.Delete of a team runs the events of the PHP model.
package teamrecords

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/sqltext"

	// The model events of shared variables.
	_ "app/internal/envvars"
	"app/models"
)

func init() {
	apiwrite.RegisterHook("team", "deleting", deleteOwned)
	apiwrite.RegisterHook("team", "deleted", deleteAvatar)
}

// step deletes or moves one record.
type step func(u *apiwrite.Unit) error

// steps is Team::deleteOwnedRecords(), one step for each record.
func steps(u *apiwrite.Unit, team int64) ([]step, error) {
	list := []step{func(u *apiwrite.Unit) error { return revokeTokens(u, team) }}
	remove := func(kind string, where sqltext.SQL) error {
		records, err := u.List(kind, "id", "team_id=$1"+where, team)
		for _, record := range records {
			list = append(list, func(u *apiwrite.Unit) error {
				// A deleted GitHub App deletes its private key, and a deleted key can be the one of an App.
				if err := u.Refresh(record); err != nil {
					return err
				}
				return u.Delete(record)
			})
		}
		return err
	}
	if err := remove("private_key", ""); err != nil {
		return nil, err
	}
	sources := []string{"github_app", "gitlab_app", "gitea_app"}
	for _, kind := range sources {
		// The sources of the whole instance stay available.
		records, err := u.List(kind, "id", "team_id=$1 AND is_system_wide", team)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			list = append(list, func(u *apiwrite.Unit) error {
				if err := record.Set("team_id", int64(0)); err != nil {
					return err
				}
				return u.Save(record)
			})
		}
	}
	for _, kind := range sources {
		// After its move, a source of the instance belongs to the root team, also when that is the deleted team.
		where := sqltext.SQL(" AND NOT COALESCE(is_system_wide, false)")
		if team == 0 {
			where = ""
		}
		if err := remove(kind, where); err != nil {
			return nil, err
		}
	}
	tags, err := models.ListOwned[models.Tag](u.Ctx, team, "id", "true")
	if err != nil {
		return nil, err
	}
	for _, tag := range tags {
		list = append(list, func(u *apiwrite.Unit) error { return models.Delete(u.Ctx, tag) })
	}
	for _, records := range []struct {
		kind  string
		where sqltext.SQL
	}{{"shared_environment_variable", " AND type='team'"}, {"s3_storage", ""}} {
		if err := remove(records.kind, records.where); err != nil {
			return nil, err
		}
	}
	return append(list, func(u *apiwrite.Unit) error {
		_, err := models.DeleteWhere[models.ImageScanPolicy](u.Ctx, "scope_type=$1 AND scope_id=$2", apiwrite.ModelOf("team").Class, team)
		if err == nil {
			_, err = models.DeleteWhereOwned[models.ImageScanIgnore](u.Ctx, team, "true")
		}
		return err
	}), nil
}

func deleteOwned(u *apiwrite.Unit, team *apiwrite.Record) error { return DeleteOwned(u, team.ID()) }

// DeleteOwned deletes the records and keeps the team.
func DeleteOwned(u *apiwrite.Unit, team int64) error {
	list, err := steps(u, team)
	for _, run := range list {
		if err == nil {
			err = run(u)
		}
	}
	return err
}

// Delete is $team->delete() outside of a transaction: a record that cannot be deleted stops it, and the records before it
// stay deleted.
func Delete(ctx context.Context, write *apiwrite.Service, id int64) error {
	var list []step
	err := write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		list, err = steps(u, id)
		return err
	})
	for _, run := range list {
		if err == nil {
			err = write.InTx(ctx, run)
		}
	}
	if err != nil {
		return err
	}
	return write.InTx(ctx, func(u *apiwrite.Unit) error {
		team, err := models.Load[models.Team](u.Ctx, "id=$1", id)
		if err != nil || team == nil {
			return err
		}
		return models.Delete(u.Ctx, team)
	})
}

// revokeTokens is RevokeUserTeamTokens::forTeam().
func revokeTokens(u *apiwrite.Unit, team int64) error {
	user := apiwrite.ModelOf("user").Class
	tokens, err := models.List[models.PersonalAccessToken](u.Ctx, "id", "team_id=$1 AND tokenable_type=$2", strconv.FormatInt(team, 10), user)
	if err != nil {
		return err
	}
	for _, token := range tokens {
		if err := models.Delete(u.Ctx, token); err != nil {
			return err
		}
	}
	for _, token := range tokens {
		if err := u.Audit("system.api_token.revoked", apiwrite.M("team_id", team, "api_token_name", token.Name,
			"token_owner_id", token.TokenableID, "reason", "team_deleted")); err != nil {
			return err
		}
	}
	return nil
}

// deleteAvatar is TeamAvatarStorageService::deleteTeamFile(). A file that cannot be deleted does not keep the team.
func deleteAvatar(u *apiwrite.Unit, team *apiwrite.Record) error {
	path := team.Text("avatar_path")
	if path == "" {
		return nil
	}
	if team.Text("avatar_storage_type") != "s3" {
		u.AfterCommit(func(context.Context) error {
			root, err := os.OpenRoot(filepath.Join(remote.ConfigFromEnv().StorageDir, "app/images"))
			if err != nil {
				return nil
			}
			defer root.Close()
			if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Printf("cannot delete the picture of team %d", team.ID())
			}
			return nil
		})
		return nil
	}
	found, err := models.Exists[models.S3Storage](u.Ctx, "id=$1 AND type='s3' AND is_usable", team.Raw("avatar_s3_storage_id"))
	if err != nil || !found {
		return err
	}
	storage, err := outbound.LoadStorage(u.Ctx, u.Effects.Writer, u.Crypt, apiwrite.Int(team.Raw("avatar_s3_storage_id")))
	if err != nil {
		return err
	}
	u.AfterCommit(func(ctx context.Context) error {
		if _, err := u.HTTP.S3(ctx, storage, "DeleteObject", path, nil, nil); err != nil {
			log.Printf("cannot delete the picture of team %d", team.ID())
		}
		return nil
	})
	return nil
}
