package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"app/bootstrap"
	"app/bootstrap/web"
	"app/internal/config"
	"app/internal/ingress"
)

const serverAddress = "127.0.0.1:8081"

func init() {
	register("server", "Runs the web pages, the API, the realtime server and the terminal server in one process", runServer)
	register("api", "Runs only the API, for tests: api --port 8081, or api --request for one JSON request from stdin", runAPI)
	register("web", "Runs only the web pages on COOLIFY_GO_WEB_LISTEN, for tests", runWeb)
}

// runServer answers all requests of an installation without PHP. It needs the environment that "coolify start" prepares.
func runServer(ctx context.Context, _ []string) error {
	s, _ := config.Use()
	// The dashboard must stay available when a number is wrong, so that people can find the reason.
	if err := s.Err("api", "audit"); err != nil {
		log.Printf("ERROR  %v. The default applies.", err)
	}
	ctx, stop := context.WithCancel(ctx)
	var others sync.WaitGroup
	defer others.Wait()
	defer stop()
	// These have their own ports. A problem of one, such as a missing secret, does not stop the pages and the API.
	for name, serve := range map[string]func(context.Context, []string) error{"realtime": serveRealtime, "terminal": serveTerminal, "nodes": serveNodes} {
		others.Go(func() {
			repeat(ctx, func() error { return serve(ctx, nil) }, func(err error) { log.Printf("WARN  %s ended (%v). It starts again.", name, err) })
		})
	}
	return bootstrap.API(func(api http.Handler) error {
		if s.Headless {
			log.Print("server: headless, so there are no web pages")
			return listen(ctx, split(api, http.HandlerFunc(headless)))
		}
		if err := s.Err("session"); err != nil {
			return err
		}
		return web.Pages(func(pages http.Handler) error { return listen(ctx, split(api, pages)) })
	})
}

func listen(ctx context.Context, handler http.Handler) error {
	log.Printf("server: listening on %s", serverAddress)
	return ingress.Serve(ctx, &http.Server{
		Addr: serverAddress, Handler: handler, MaxHeaderBytes: 64 << 10,
		// PHP-FPM allows 99 seconds for a request, and a handler that needs more time sets its own deadline. Nginx keeps an
		// idle connection for 60 seconds, so Go must not close it first: Nginx cannot send a POST again when that happens.
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 99 * time.Second, IdleTimeout: 2 * time.Minute,
	}, ingress.StopTime)
}

// split gives a request to the API or to the pages. Git providers send POST to /webhooks/, and the browser opens the redirect pages
// there with GET.
func split(api, pages http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if strings.HasPrefix(path, "/api/") || path == "/mcp" || r.Method == http.MethodPost && strings.HasPrefix(path, "/webhooks/") {
			api.ServeHTTP(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	})
}

// headless answers in place of the pages. The terminal server asks a page for the login of its user, so it refuses everybody.
func headless(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "This Coolify runs without web pages (COOLIFY_HEADLESS). Use the API at /api/v1.", http.StatusNotFound)
}

func runAPI(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("api", flag.ContinueOnError)
	request := flags.Bool("request", false, "answer one JSON request from stdin, for the comparison with PHP")
	port := flags.Int("port", 0, "listen on this loopback port")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *request == (*port != 0) || *port < 0 || *port > 65535 {
		return errors.New("api needs --port or --request")
	}
	if _, err := config.Use("api", "audit"); err != nil {
		return err
	}
	if *request {
		return bootstrap.Request()
	}
	return bootstrap.Serve(ctx, *port)
}

func runWeb(ctx context.Context, _ []string) error {
	if _, err := config.Use("session"); err != nil {
		return err
	}
	return web.Run(ctx)
}
