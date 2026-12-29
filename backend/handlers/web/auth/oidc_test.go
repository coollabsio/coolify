package auth

import (
	"testing"

	"app/internal/apiwrite"
)

func TestOnlyTheSourceOfTheAddressCanVerifyIt(t *testing.T) {
	m := apiwrite.M
	for name, test := range map[string]struct {
		claims, info *apiwrite.Map
		want         bool
	}{
		"ID token":                      {m("sub", "1", "email", "a@x.test", "email_verified", true), m("sub", "1"), true},
		"Entra ID token":                {m("sub", "1", "email", "a@x.test", "xms_edov", true), m("sub", "1"), true},
		"userinfo":                      {m("sub", "1"), m("sub", "1", "email", "a@x.test", "email_verified", true), true},
		"userinfo with the same":        {m("sub", "1", "email", "a@x.test"), m("sub", "1", "email", "A@x.test", "email_verified", true), true},
		"userinfo with another address": {m("sub", "1", "email", "a@x.test"), m("sub", "1", "email", "b@x.test", "email_verified", true), false},
		"ID token without the address":  {m("sub", "1", "email_verified", true), m("sub", "1", "email", "a@x.test"), false},
		"userinfo without a subject":    {m("sub", "1"), m("email", "a@x.test", "email_verified", true), false},
		"nobody":                        {m("sub", "1", "email", "a@x.test"), m("sub", "1"), false},
	} {
		if got := verifiesEmail(test.claims, test.info); got != test.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}
