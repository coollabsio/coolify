package apiwrite

import (
	"errors"
	"fmt"
	"slices"
)

func init() {
	// GithubApp::booted()
	RegisterHook("github_app", "saved", func(u *Unit, rec *Record) error {
		if created := rec.OriginalRaw("id") == nil; created || slices.Contains(rec.Changed, "private_key_id") {
			u.forgetWeakKeys(rec)
		}
		return nil
	})
	RegisterHook("github_app", "deleted", func(u *Unit, rec *Record) error {
		u.forgetWeakKeys(rec)
		return nil
	})
	RegisterHook("github_app", "deleting", deletingGithubApp)
	unused := func(name string) Hook {
		return func(u *Unit, rec *Record) error {
			count, err := u.SourceApplications(rec)
			if err == nil && count > 0 {
				err = errors.New("this " + name + " source is being used by an application")
			}
			return err
		}
	}
	RegisterHook("gitlab_app", "deleting", unused("GitLab"))
	RegisterHook("gitea_app", "deleting", unused("Gitea"))
	// GitlabApp::webhookToken(). Older rows have the token in plain text.
	RegisterMutator("gitlab_app", "webhook_token", func(u *Unit, _ *Record, value any) (any, error) {
		if value == nil || value == "" {
			return value, nil
		}
		return u.Crypt.EncryptString(String(value)), nil
	})
	RegisterAccessor("gitlab_app", "webhook_token", func(u *Unit, _ *Record, value any) (any, error) {
		return GitlabWebhookToken(u, value), nil
	})
}

// GitlabWebhookToken is $gitlabApp->webhook_token for the stored value.
func GitlabWebhookToken(u *Unit, stored any) any {
	if text, ok := stored.(string); ok && text != "" {
		if plain, err := u.Crypt.DecryptString(text); err == nil {
			return plain
		}
	}
	return stored
}

// SourceApplications counts the applications, cluster applications and cluster stacks of a GitHub, GitLab or Gitea source.
func (u *Unit) SourceApplications(source *Record) (count int64, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT (SELECT count(*) FROM applications WHERE source_id=$1 AND source_type=$2 AND deleted_at IS NULL)+(SELECT count(*) FROM node_workloads WHERE "+
		source.Model.Type+"_id=$1)+(SELECT count(*) FROM node_stacks WHERE "+source.Model.Type+"_id=$1)",
		source.ID(), source.Model.Class).Scan(&count)
	return count, err
}

func deletingGithubApp(u *Unit, rec *Record) error {
	count, err := u.SourceApplications(rec)
	if err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("the GitHub App is in use by %d applications", count)
	}
	// The runner rows cascade with the App, so live containers would lose their cleanup.
	runners, err := u.Exists(`github_runner_configs WHERE github_app_id=$1 AND is_enabled
	 UNION ALL SELECT 1 FROM github_runner_executions WHERE github_app_id=$1 AND status IN ('provisioning','idle','running')`, rec.ID())
	if err != nil {
		return err
	}
	if runners {
		return errors.New("servers use the GitHub App for GitHub Actions runners")
	}
	key, err := u.Load("private_key", "id=$1 AND team_id=$2", rec.Raw("private_key_id"), rec.Raw("team_id"))
	if err != nil || key == nil {
		return err
	}
	used, err := u.KeyInUse(key.ID(), rec.ID())
	if err != nil || used {
		return err
	}
	return u.Delete(key)
}
