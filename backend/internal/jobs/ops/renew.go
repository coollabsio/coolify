package ops

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"app/internal/live"
	"app/internal/proxy"
	"app/internal/serverstate"
)

func init() {
	live.Register("RenewTraefikCertificateJob", renewTraefikCertificate, live.Options{
		Timeout: 10 * time.Minute, MaxExceptions: 1, RetryUntil: time.Hour,
		Overlap: &live.Overlap{ExpireAfter: 11 * time.Minute, Release: true, ReleaseAfter: 30 * time.Second,
			Key: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
				_, server, err := load(ctx, d, raw)
				if err != nil {
					return "", err
				}
				return "renew-traefik-certificate-" + server.UUID, nil
			}},
	})
}

const (
	renewalChecks   = 60
	renewalInterval = 5 * time.Second
)

// renewTraefikCertificate deletes a certificate and restarts the proxy, so that Traefik asks for a new one. It puts the
// old certificate back when no new one arrives.
func renewTraefikCertificate(ctx context.Context, d *live.Deps, raw json.RawMessage) (err error) {
	var args struct{ CertificateID string }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	// A proxy that only PHP can start must not lose its certificate first.
	if err := withProxy(ctx, d, raw, (*proxy.Proxy).CheckStart); err != nil {
		return err
	}
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	files := proxy.Files{Env: env, Server: server}
	original, _, err := files.AcmeContents(ctx)
	if err != nil {
		return err
	}
	store, err := proxy.ParseAcme(original)
	if err != nil {
		return err
	}
	certificates, err := store.Certificates()
	if err != nil {
		return err
	}
	index := slices.IndexFunc(certificates, func(c proxy.Certificate) bool { return c.ID == args.CertificateID })
	if index < 0 {
		return nil
	}
	contents, err := store.Without(args.CertificateID)
	if err != nil {
		return err
	}
	if err := files.SaveAcme(ctx, contents); err != nil {
		return err
	}
	restart := func() error { return restartInside(ctx, d, env, server, raw) }
	renewed, err := awaitRenewal(ctx, files, restart, certificates[index])
	if renewed {
		return err
	}
	if failed := putBack(ctx, files, original, args.CertificateID); failed != nil {
		return errors.Join(err, failed)
	}
	return errors.Join(err, restart())
}

// awaitRenewal tells if Traefik stored another certificate for the domain of old.
func awaitRenewal(ctx context.Context, files proxy.Files, restart func() error, old proxy.Certificate) (bool, error) {
	if err := restart(); err != nil {
		return false, err
	}
	for range renewalChecks {
		select {
		case <-time.After(renewalInterval):
		case <-ctx.Done():
			return false, ctx.Err()
		}
		contents, found, err := files.AcmeContents(ctx)
		if err != nil {
			return false, err
		}
		if !found {
			continue
		}
		store, err := proxy.ParseAcme(contents)
		if err != nil {
			return false, err
		}
		certificates, err := store.Certificates()
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(certificates, func(c proxy.Certificate) bool { return c.Domain == old.Domain && c.ID != old.ID }) {
			return true, nil
		}
	}
	return false, nil
}

func putBack(ctx context.Context, files proxy.Files, original, id string) error {
	contents, found, err := files.AcmeContents(ctx)
	if err != nil {
		return err
	}
	if !found {
		return files.SaveAcme(ctx, original)
	}
	current, err := proxy.ParseAcme(contents)
	if err != nil {
		return err
	}
	backup, err := proxy.ParseAcme(original)
	if err != nil {
		return err
	}
	if contents, err = current.WithFrom(backup, id); err != nil {
		return err
	}
	return files.SaveAcme(ctx, contents)
}

// restartInside is RestartProxyJob::dispatchSync(): a restart that runs already makes this one unnecessary.
func restartInside(ctx context.Context, d *live.Deps, env *serverstate.Env, server *serverstate.Server, raw json.RawMessage) error {
	release, ok, err := env.Cache.Lock(ctx, proxy.RestartLock(server), 2*time.Minute)
	if err != nil || !ok {
		return err
	}
	defer release()
	err = restartProxy(ctx, d, raw)
	if errors.Is(err, live.ErrRunInPHP) {
		// The certificate store has changed, so the job cannot start again in PHP.
		return errors.New("the proxy got a resource that only PHP can serve")
	}
	return err
}
