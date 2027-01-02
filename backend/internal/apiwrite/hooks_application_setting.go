package apiwrite

func init() {
	// ApplicationSetting::isStatic(). It saves the application at once.
	RegisterMutator("application_setting", "is_static", func(u *Unit, rec *Record, value any) (any, error) {
		app, err := u.Load("application", "id=$1", rec.Raw("application_id"))
		if err != nil || app == nil {
			return value, err
		}
		if Bool(value) {
			if err := app.Set("ports_exposes", 80); err != nil {
				return nil, err
			}
		}
		return value, u.Save(app)
	})
}
