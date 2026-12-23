package notify

import (
	"context"
	"os"

	"app/internal/apiwrite"
	"app/internal/live"
)

// load reads one record with its casts, outside of a longer transaction. It is nil when there is no row.
func load(ctx context.Context, d *live.Deps, kind, where string, args ...any) (rec *apiwrite.Record, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rec, err = u.Load(kind, where, args...)
		return err
	})
	return rec, err
}

// InstanceSettings is instanceSettings().
func InstanceSettings(ctx context.Context, d *live.Deps) (*apiwrite.Record, error) {
	rec, err := load(ctx, d, "instance_settings", "id=$1", 0)
	if err == nil && rec == nil {
		return nil, live.ErrMissingModel
	}
	return rec, err
}

// BaseURL is base_url(): the domain of the instance, or its public address.
func BaseURL(settings *apiwrite.Record) string {
	port := env("APP_PORT", "8000")
	if fqdn := settings.Text("fqdn"); fqdn != "" && fqdn != "0" {
		return fqdn
	}
	if ip := settings.Text("public_ipv4"); ip != "" {
		if os.Getenv("APP_ENV") == "local" {
			ip = "localhost"
		}
		return "http://" + ip + ":" + port
	}
	if ip := settings.Text("public_ipv6"); ip != "" {
		return "http://[" + ip + "]:" + port
	}
	return AppURL()
}
