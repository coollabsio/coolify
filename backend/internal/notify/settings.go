package notify

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// load reads one record with its casts, outside of a longer transaction. It is nil when there is no row.
func load(ctx context.Context, d *live.Deps, kind string, where sqltext.SQL, args ...any) (rec *apiwrite.Record, err error) {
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

// BaseURL is base_url(): the domain of the instance, or its public address.
func BaseURL(settings *models.InstanceSettings) string {
	fqdn, ipv4, ipv6 := phpvalue.OrEmpty(settings.FQDN), phpvalue.OrEmpty(settings.PublicIPv4), phpvalue.OrEmpty(settings.PublicIPv6)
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
