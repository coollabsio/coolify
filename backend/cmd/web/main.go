// web serves signed-in pages of the Svelte interface from Go. It is off by default: nothing starts it, it listens on
// loopback only, and it answers "501" with X-Coolify-Runtime: unported for everything that PHP must serve.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"app/bootstrap"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := bootstrap.Web(ctx); err != nil {
		log.Fatal(err)
	}
}
