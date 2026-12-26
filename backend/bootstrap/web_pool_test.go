package bootstrap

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
	if stats := db.Stats(); stats.MaxIdleClosed > 0 || stats.OpenConnections > 8 {
		t.Errorf("%d connections are open and %d were closed", stats.OpenConnections, stats.MaxIdleClosed)
	}
}
