package webshell

import (
	"encoding/json"
	"testing"
	"time"
)

func TestInstancePostgres(t *testing.T) {
	const upgrade = `{"major":19,"command":"/data/coolify/source/upgrade-postgres.sh 19"}`
	for _, test := range []struct {
		name, version, host, now, want string
		warns                          bool
	}{
		{"supported", "15.20 (Debian 15.20-1.pgdg13+1)", "coolify-db", "2027-05-10", `{"version":"15.20","supportedUntil":"November 2027","isSupportEnding":false,"upgrade":` + upgrade + `}`, false},
		{"six months before the end", "15.20", "coolify-db", "2027-05-12", `{"version":"15.20","supportedUntil":"November 2027","isSupportEnding":true,"upgrade":` + upgrade + `}`, true},
		{"external", "14.1", "db.internal", "2027-05-12", `{"version":"14.1","supportedUntil":"November 2026","isSupportEnding":true,"upgrade":null}`, false},
		{"target", "19.0", "coolify-db", "2040-01-01", `{"version":"19.0","supportedUntil":null,"isSupportEnding":false,"upgrade":null}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			now, err := time.Parse(time.DateOnly, test.now)
			if err != nil {
				t.Fatal(err)
			}
			p := newPostgres(test.version, test.host, now)
			got, err := json.Marshal(p.Props())
			if err != nil || string(got) != test.want {
				t.Errorf("got %s %v, want %s", got, err, test.want)
			}
			if p.NeedsUpgrade() != test.warns {
				t.Errorf("warning is %t", p.NeedsUpgrade())
			}
		})
	}
}
