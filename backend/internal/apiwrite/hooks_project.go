package apiwrite

import (
	"strings"

	"app/internal/phpvalue"
)

func init() {
	RegisterMutator("environment", "name", func(_ *Unit, _ *Record, value any) (any, error) {
		return strings.ReplaceAll(phpvalue.StrTrim(phpvalue.ASCIILower(String(value))), "/", "-"), nil
	})
	RegisterHook("project", "created", func(u *Unit, rec *Record) error {
		if _, err := u.Create("project_setting", M("project_id", rec.ID())); err != nil {
			return err
		}
		_, err := u.Create("environment", M("name", "production", "project_id", rec.ID()))
		return err
	})
	// Environment::deleting() iterates a relation object, which deletes nothing. The database deletes the shared variables.
	RegisterHook("environment", "deleting", func(*Unit, *Record) error { return nil })
	RegisterHook("project", "deleting", func(u *Unit, rec *Record) error {
		environments, err := u.List("environment", "id", "project_id=$1", rec.ID())
		if err != nil {
			return err
		}
		for _, environment := range environments {
			if err := u.Delete(environment); err != nil {
				return err
			}
		}
		_, err = u.Tx.ExecContext(u.Ctx, "DELETE FROM project_settings WHERE project_id=$1", rec.ID())
		return err
	})
}
