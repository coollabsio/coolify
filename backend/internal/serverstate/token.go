package serverstate

import (
	"context"
	"errors"
	"regexp"

	"app/internal/apiwrite"
)

var sentinelToken = regexp.MustCompile(`\A[a-zA-Z0-9._\-+=/]+\z`)

// SentinelToken is ensureValidSentinelToken(): it replaces a token that is missing, unreadable or unsafe.
func (e *Env) SentinelToken(ctx context.Context, s *Server) (token string, err error) {
	err = e.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := u.Load("server_setting", "id=$1", s.Settings.ID)
		if err != nil || settings == nil {
			return errors.Join(err, errors.New("the server has no settings"))
		}
		if token, _ = settings.Get("sentinel_token").(string); sentinelToken.MatchString(token) {
			return nil
		}
		server, err := u.Load("server", "id=$1", s.ID)
		if err != nil || server == nil {
			return errors.Join(err, errors.New("the server is gone"))
		}
		if err := u.GenerateSentinelToken(settings, server); err != nil {
			return err
		}
		token, _ = settings.Get("sentinel_token").(string)
		return u.SaveQuietly(settings)
	})
	return token, err
}
