package databases

import (
	"regexp"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/secretmanager"
	"app/models"
)

// RequirePass matches a directive with a value, excluding comments and other directives.
var RequirePass = regexp.MustCompile(`(?m)^[ \t]*requirepass[ \t]+\S`)

// PasswordOverride explains why changing the stored password would have no effect.
// A nil configuration keeps the stored configuration. Never fetch a remote secret here.
func PasswordOverride(u *apiwrite.Unit, db *apiwrite.Record, conf any) (*string, error) {
	switch db.Model.Type {
	case "standalone_keydb":
		if conf == nil {
			conf = db.Get("keydb_conf")
		}
		if RequirePass.MatchString(apiwrite.String(conf)) {
			return new("The requirepass directive in the KeyDB configuration sets the password. Change it there."), nil
		}
	case "standalone_dragonfly":
	default:
		return nil, nil
	}
	owner, err := envvars.OwnerOf(u, db)
	if err != nil {
		return nil, err
	}
	variable, err := owner.Find("REDIS_PASSWORD", false)
	if err != nil || variable == nil {
		return nil, err
	}
	stored, err := envvars.Value(u, variable)
	if err != nil {
		return nil, err
	}
	value, err := owner.Resolve(stored, nil, envvars.Everything)
	if err != nil || value == nil || apiwrite.Blank(*value) {
		return nil, err
	}
	if apiwrite.Bool(db.Get("legacy_password_quoting")) {
		if !secretmanager.HasReference(*value) {
			return nil, nil
		}
		if variable.IsLiteral {
			linked, err := models.Exists[models.SecretManagerLink](u.Ctx, "resourceable_type=$1 AND resourceable_id=$2", db.Model.Class, db.ID())
			if err != nil || !linked {
				return nil, err
			}
		}
	}
	return new("The REDIS_PASSWORD environment variable sets the password. Change it there."), nil
}
