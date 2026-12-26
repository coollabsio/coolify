package main

import (
	"context"

	"app/internal/handoff"
	"app/internal/jobs/messages"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/webauth"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { app.Mail = accountMail{app} })
}

// accountMail sends the emails of the sign-in pages through the settings of the instance.
type accountMail struct{ app *webauth.App }

func (m accountMail) deps() *live.Deps {
	service := m.app.Write
	queue, _ := service.Queue.(*handoff.Queue)
	return &live.Deps{DB: m.app.DB, Redis: m.app.Redis, CachePrefix: m.app.CachePrefix, Queue: queue, Remote: service.Remote, HTTP: service.HTTP,
		Write: service, Key: m.app.Crypt, Now: m.app.Now, Instance: live.Instance{Version: m.app.Version}}
}

func (m accountMail) ResetPassword(ctx context.Context, email, token string) error {
	d := m.deps()
	settings, err := notify.InstanceSettings(ctx, d)
	if err != nil {
		return err
	}
	return notify.SendInstance(ctx, d, settings, notify.ResetPassword(notify.BaseURL(settings), email, token), false, email, "")
}

func (m accountMail) VerifyEmail(ctx context.Context, user int64) error {
	return messages.SendVerificationEmail(ctx, m.deps(), user)
}
