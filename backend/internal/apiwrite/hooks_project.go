package apiwrite

import "strings"

func init() {
	RegisterMutator("environment", "name", func(_ *Unit, _ *Record, value any) (any, error) {
		return strings.ReplaceAll(Trim(Lower(String(value))), "/", "-"), nil
	})
	RegisterHook("project", "created", func(u *Unit, rec *Record) error {
		if _, err := u.Create("project_setting", M("project_id", rec.ID())); err != nil {
			return err
		}
		_, err := u.Create("environment", M("name", "production", "project_id", rec.ID()))
		return err
	})
}
