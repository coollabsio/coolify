package apiwrite

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"app/internal/sshkeys"
)

// AllowLegacyKey in Extra is PrivateKey::$allowLegacyKey: the record accepts any key that can be loaded.
const AllowLegacyKey = "allow legacy key"

func init() {
	RegisterHook("private_key", "saving", savingPrivateKey)
	RegisterHook("private_key", "saved", func(u *Unit, rec *Record) error {
		u.forgetWeakKeys(rec)
		if !slices.Contains(rec.Changed, "private_key") {
			return nil
		}
		uuid, private, id := rec.UUID(), rec.Text("private_key"), rec.ID()
		// PHP also keeps the changed key when its file cannot be written: the
		// next command compares the file with the database.
		u.AfterCommit(func(context.Context) error {
			if u.Remote.StoreKey(uuid, private) != nil {
				log.Printf("cannot store the file of the changed SSH key %s", uuid)
			}
			return nil
		})
		u.RefreshKeyConnections(id)
		return nil
	})
	RegisterHook("private_key", "deleted", func(u *Unit, rec *Record) error {
		u.forgetWeakKeys(rec)
		uuid := rec.UUID()
		u.AfterCommit(func(context.Context) error {
			if u.Remote != nil && u.Remote.DeleteKey(uuid) != nil {
				log.Printf("cannot delete the file of the SSH key %s", uuid)
			}
			return nil
		})
		return nil
	})
}

func (u *Unit) forgetWeakKeys(rec *Record) {
	team := ""
	if id := rec.Raw("team_id"); id != nil {
		team = String(id)
	}
	u.ForgetCache(fmt.Sprintf("team:%s:has-weak-private-keys", team))
}

func savingPrivateKey(u *Unit, rec *Record) error {
	private := sshkeys.Format(rec.Text("private_key"))
	stored, _ := rec.Original("private_key").(string)
	if err := rec.Set("private_key", private); err != nil {
		return err
	}
	// Only a new or changed key is checked, so an older key can still be renamed.
	if !rec.Exists || unixLines(private) != unixLines(sshkeys.Format(stored)) {
		check := sshkeys.ValidationError
		if rec.Extra[AllowLegacyKey] == true {
			check = sshkeys.LoadError
		}
		if message := check(private); message != "" {
			return &ValidationError{"private_key", message}
		}
	}
	fingerprint := sshkeys.Fingerprint(private)
	if fingerprint == "" {
		return rec.Set("fingerprint", nil)
	}
	if err := rec.Set("fingerprint", fingerprint); err != nil {
		return err
	}
	var id any
	if rec.Exists {
		id = rec.ID()
	}
	taken, err := u.KeyExists(fingerprint, rec.Raw("team_id"), id)
	if err == nil && taken {
		return &ValidationError{"private_key", "This private key already exists."}
	}
	return err
}

// KeyExists is PrivateKey::fingerprintExists(). except is nil or the key that does not count.
func (u *Unit) KeyExists(fingerprint string, team, except any) (bool, error) {
	if fingerprint == "" || team == nil {
		return false, nil
	}
	return u.Exists("private_keys WHERE team_id=$1 AND fingerprint=$2 AND ($3::bigint IS NULL OR id<>$3)", team, fingerprint, except)
}

// KeyInUse is PrivateKey::isInUse(). A GitHub App can be left out.
func (u *Unit) KeyInUse(id, exceptGithubApp int64) (bool, error) {
	var used bool
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT EXISTS(SELECT 1 FROM servers WHERE private_key_id=$1 AND deleted_at IS NULL)
	 OR EXISTS(SELECT 1 FROM s3_storages WHERE private_key_id=$1)
	 OR EXISTS(SELECT 1 FROM applications WHERE private_key_id=$1 AND deleted_at IS NULL)
	 OR EXISTS(SELECT 1 FROM github_apps WHERE private_key_id=$1 AND id<>$2)
	 OR EXISTS(SELECT 1 FROM gitlab_apps WHERE private_key_id=$1)
	 OR EXISTS(SELECT 1 FROM gitea_apps WHERE private_key_id=$1)
	 OR EXISTS(SELECT 1 FROM nodes WHERE private_key_id=$1)
	 OR EXISTS(SELECT 1 FROM node_workloads WHERE private_key_id=$1)
	 OR EXISTS(SELECT 1 FROM node_stacks WHERE private_key_id=$1)`, id, exceptGithubApp).Scan(&used)
	return used, err
}

func unixLines(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }
