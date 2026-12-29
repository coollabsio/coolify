package downtime

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestThePassOfAnHTTPSRequestStaysOnHTTPS(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	mode := &Mode{Secret: "secret"}
	for _, secure := range []bool{true, false} {
		pass := mode.Pass(now, "/", "", secure)
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(pass)
		if pass.Secure != secure || !pass.HttpOnly || !mode.Bypassed(r, now) {
			t.Errorf("secure %t: %s", secure, pass)
		}
	}
}
