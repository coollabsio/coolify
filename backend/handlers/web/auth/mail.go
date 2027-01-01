package auth

import (
	"context"

	"app/internal/handoff"
	"app/internal/jobs/messages"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/webauth"
)

// Mail sends the emails of the sign-in pages through the settings of the instance.
type Mail struct{ app *webauth.App }

func NewMail(app *webauth.App) Mail { return Mail{app} }

func (m Mail) deps() *live.Deps {
	service := m.app.Write
	queue, _ := service.Queue.(*handoff.Queue)
	return &live.Deps{DB: m.app.DB, Redis: m.app.Redis, CachePrefix: m.app.CachePrefix, Queue: queue, Remote: service.Remote, HTTP: service.HTTP,
		Write: service, Key: m.app.Crypt, Now: m.app.Now, Instance: live.Instance{Version: m.app.Version, Cloud: service.Cloud}}
}

func (m Mail) ResetPassword(ctx context.Context, email, token string) error {
	d := m.deps()
	settings, err := notify.Settings(ctx, d)
	if err != nil {
		return err
	}
	return notify.SendInstance(ctx, d, settings, notify.ResetPassword(notify.BaseURL(settings), email, token), false, email, "")
}

func (m Mail) VerifyEmail(ctx context.Context, user int64) error {
	return messages.SendVerificationEmail(ctx, m.deps(), user)
}
