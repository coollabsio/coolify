package web

import (
	"os"
	"sync"
	"testing"
)

func TestParallelWebRequestsReuseTheirConnections(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := openPool(url, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var requests sync.WaitGroup
	for range 32 {
		requests.Go(func() {
			if _, err := db.ExecContext(t.Context(), `SELECT pg_sleep(0.02)`); err != nil {
				t.Error(err)
			}
		})
	}
	requests.Wait()
	if stats := db.Raw().Stats(); stats.MaxIdleClosed > 0 || stats.OpenConnections > 8 {
		t.Errorf("%d connections are open and %d were closed", stats.OpenConnections, stats.MaxIdleClosed)
	}
}

func TestAWebQueryHasATimeLimit(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := openPool(url, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var limit string
	if err := db.QueryRowContext(t.Context(), `SHOW statement_timeout`).Scan(&limit); err != nil || limit != "30s" {
		t.Fatalf("the limit is %q: %v", limit, err)
	}
}
