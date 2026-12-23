// Command maintenance exercises one scheduler tick in the isolated comparison.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"app/internal/maintenance"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "expected one RFC3339 fixture timestamp")
		os.Exit(2)
	}
	now, err := time.Parse(time.RFC3339, os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid fixture timestamp")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result, err := maintenance.Tick(ctx, os.Getenv("TEST_DATABASE_URL"), os.Getenv("LARAVEL_GO_TEST_SCHEMA"), now)
	if err != nil {
		fmt.Fprintln(os.Stderr, "maintenance comparison failed")
		os.Exit(1)
	}
	json.NewEncoder(os.Stdout).Encode(result)
}
