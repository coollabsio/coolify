package backups

import (
	"strings"
	"testing"
)

func TestAFailedDumpHidesThePasswordOfItsAccount(t *testing.T) {
	r := &databaseRun{account: &account{"wp", "Zx9kQmYt2LpR"}, postgresPassword: "pgSecret77", mongo: account{"root", "mongoSecret77"}}
	text := "mysqldump " + r.account.login() + " pgSecret77 mongoSecret77"
	got := redactLocked(text, r.passwords())
	for _, secret := range []string{"Zx9kQmYt2LpR", "pgSecret77", "mongoSecret77"} {
		if strings.Contains(got, secret) {
			t.Errorf("%s stays in %q", secret, got)
		}
	}
}
