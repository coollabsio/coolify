package apiwrite

import "app/internal/cryptreader"

func init() {
	// The column has the text without PHP serialization.
	RegisterMutator("oauth_setting", "client_secret", func(u *Unit, _ *Record, value any) (any, error) {
		if !Bool(value) {
			return nil, nil
		}
		return u.Crypt.EncryptString(String(value)), nil
	})
	RegisterAccessor("oauth_setting", "client_secret", func(u *Unit, _ *Record, value any) (any, error) {
		if !Bool(value) {
			return nil, nil
		}
		return cryptreader.String(u.Crypt, String(value))
	})
}

// OAuthSecret is $oauthSetting->client_secret, or null.
func (u *Unit) OAuthSecret(rec *Record) (any, error) {
	return accessors["oauth_setting.client_secret"](u, rec, rec.Raw("client_secret"))
}
