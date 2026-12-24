package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"app/internal/ingress"
	"go.laravel.com/routing"
)

// front is what Nginx reaches. It gives PHP each request that Go must not answer: a route that is not registered, a
// wrong method, and maintenance mode, whose answer depends on the settings of "artisan down".
func (a *api) front(rt *routing.Router, next http.Handler) http.Handler {
	known := http.NewServeMux()
	seen := map[string]bool{}
	for _, route := range rt.Routes() {
		for _, method := range route.Methods {
			// A GET pattern also matches HEAD.
			if pattern := method + " " + route.URI; method != http.MethodHead && !seen[pattern] {
				seen[pattern] = true
				known.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {})
			}
		}
	}
	return ingress.Peer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := known.Handler(r); pattern == "" || a.down(r.Context()) {
			ingress.Unported(w)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (a *api) down(ctx context.Context) bool {
	if a.effects == nil {
		return false
	}
	n, err := a.effects.Redis.Exists(ctx, a.effects.Prefix+"illuminate:foundation:down").Result()
	return err != nil || n > 0
}

// serve listens on loopback until SIGTERM. A handler that needs more time than WriteTimeout calls SlowReply.
func serve(port int, handler http.Handler) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("api: listening on 127.0.0.1:%d", port)
	return ingress.Serve(ctx, &http.Server{
		Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: handler,
		// PHP-FPM allows 99 seconds for a request. Nginx keeps an idle connection for 60 seconds, so Go must not close
		// it first: Nginx cannot send a POST again when that happens.
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 99 * time.Second, IdleTimeout: 2 * time.Minute,
	}, 20*time.Second)
}
