package notify

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/models"
)

// load reads one record with its casts, outside of a longer transaction. It is nil when there is no row.
func load(ctx context.Context, d *live.Deps, kind, where string, args ...any) (rec *apiwrite.Record, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rec, err = u.Load(kind, where, args...)
		return err
	})
	return rec, err
}

// Settings is instanceSettings().
func Settings(ctx context.Context, d *live.Deps) (settings *models.InstanceSettings, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err = models.Load[models.InstanceSettings](u.Ctx, "id=0")
		if err == nil && settings == nil {
			return live.ErrMissingModel
		}
		return err
	})
	return settings, err
}

// InstanceSettings is Settings for the mail functions, which also take the settings of a team.
func InstanceSettings(ctx context.Context, d *live.Deps) (*apiwrite.Record, error) {
	rec, err := load(ctx, d, "instance_settings", "id=$1", 0)
	if err == nil && rec == nil {
		return nil, live.ErrMissingModel
	}
	return rec, err
}

// BaseURL is base_url(): the domain of the instance, or its public address.
func BaseURL(settings *models.InstanceSettings) string {
	return baseURL(phpvalue.OrEmpty(settings.FQDN), phpvalue.OrEmpty(settings.PublicIPv4), phpvalue.OrEmpty(settings.PublicIPv6))
}

// BaseURLOf is BaseURL for a record.
func BaseURLOf(settings *apiwrite.Record) string {
	return baseURL(settings.Text("fqdn"), settings.Text("public_ipv4"), settings.Text("public_ipv6"))
}

func baseURL(fqdn, ipv4, ipv6 string) string {
	port := config.Get().Port
	switch {
	case fqdn != "" && fqdn != "0":
		return fqdn
	case ipv4 != "" && config.Get().Local():
		return "http://localhost:" + port
	case ipv4 != "":
		return "http://" + ipv4 + ":" + port
	case ipv6 != "":
		return "http://[" + ipv6 + "]:" + port
	}
	return AppURL()
}
