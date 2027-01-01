package hooks

import (
	"fmt"
	"path/filepath"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/live"
	"app/internal/schema"
)

func TestSubscriptionEventsNeedACustomerEvenWithTeamMetadata(t *testing.T) {
	ctx := t.Context()
	address := "sqlite:" + filepath.Join(t.TempDir(), "billing.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(ctx, address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO teams(id,name) VALUES (1,'Team')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO team_user(team_id,user_id,role) VALUES (1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	deps := &live.Deps{DB: db, Write: &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}}
	for _, kind := range []string{"customer.subscription.created", "customer.subscription.updated"} {
		for _, customer := range []string{"null", `""`, `" "`} {
			t.Run(kind+"/"+customer, func(t *testing.T) {
				raw := fmt.Sprintf(`{"event":{"type":%q,"data":{"object":{"id":"sub_1","status":"active","customer":%s,"cancel_at_period_end":false,"metadata":{"team_id":"1","user_id":"1"}}}}}`, kind, customer)
				if err := processStripe(ctx, deps, []byte(raw)); err != nil {
					t.Fatal(err)
				}
				var count int
				if err := db.QueryRow("SELECT count(*) FROM subscriptions").Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != 0 {
					t.Fatal("created a subscription without a customer")
				}
			})
		}
	}
}
