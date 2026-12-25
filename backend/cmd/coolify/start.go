package main

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"

	"app/internal/config"
	"github.com/redis/go-redis/v9"
)

func init() {
	register("start", "Prepares the installation and runs all services. The container without PHP starts with it", start)
	register("queue:hand-back", "Give the waiting jobs to Horizon before a change to an image with PHP. Stop the container first", handBack)
}

// service is a program that must always run. It gets the settings of the installation and its own ones.
type service struct {
	argv     []string
	settings map[string]string
}

const binaries = "/usr/local/bin/"

// front answers with an error page while the services do not run, so it starts first and stops last.
var front = service{argv: []string{"nginx", "-e", "stderr", "-g", "daemon off;"}}

// services reads HORIZON_ENABLED and SCHEDULER_ENABLED, which give the nodes of Coolify Cloud different work.
func services() []service {
	limit := func(fallback string) string { return cmp.Or(os.Getenv("COOLIFY_GO_MEMORY_LIMIT"), fallback) }
	list := []service{
		{[]string{binaries + "coolify-go", "--port", "8081"}, map[string]string{"COOLIFY_GO_WEBHOOKS": "true", "COOLIFY_GO_MCP": "true", "GOMEMLIMIT": limit("256MiB")}},
		{[]string{binaries + "coolify-go-web"}, map[string]string{"COOLIFY_GO_WEB_LISTEN": "127.0.0.1:8082", "GOMEMLIMIT": limit("256MiB")}},
		{[]string{binaries + "coolify", "realtime"}, map[string]string{"GOMEMLIMIT": limit("256MiB")}},
		{[]string{binaries + "coolify", "terminal"}, map[string]string{"GOMEMLIMIT": limit("256MiB")}},
	}
	jobs, schedule := config.Bool("HORIZON_ENABLED", true), config.Bool("SCHEDULER_ENABLED", true)
	worker := service{[]string{binaries + "coolify-go-worker"}, map[string]string{
		"COOLIFY_GO_WORKER": "true", "COOLIFY_GO_SCHEDULER": fmt.Sprint(schedule), "GOMEMLIMIT": limit("512MiB"),
		// "docker stop" kills the container after 10 seconds, and a stopped job needs time to store its result.
		"COOLIFY_GO_WORKER_GRACE": cmp.Or(os.Getenv("COOLIFY_GO_WORKER_GRACE"), "5"),
	}}
	if !jobs {
		fmt.Println("   INFO  The worker is disabled.")
		worker.argv = append(worker.argv, "-schedule")
	}
	if !schedule {
		fmt.Println("   INFO  The scheduler is disabled.")
	}
	if jobs || schedule {
		list = append(list, worker)
	}
	return list
}

func start(ctx context.Context, _ []string) error {
	// Each start of a service reads .env again.
	container := os.Environ()
	if err := config.Load(); err != nil {
		return err
	}
	fronting, stopFront := context.WithCancel(context.WithoutCancel(ctx))
	var last, running sync.WaitGroup
	defer last.Wait()
	defer stopFront()
	last.Go(func() { front.supervise(fronting, container) })

	if err := awaitStores(ctx); ctx.Err() != nil {
		return nil
	} else if err != nil {
		return err
	}
	// A failed step does not stop the start, so that people can sign in and find the reason.
	for _, step := range []string{"migrate", "start:seeder", "app:init"} {
		if err := (service{argv: []string{binaries + "coolify", step}}).run(ctx, container); err != nil && ctx.Err() == nil {
			fmt.Printf("   ERROR  coolify %s: %v\n", step, err)
		}
	}
	for _, s := range services() {
		running.Go(func() { s.supervise(ctx, container) })
	}
	fmt.Println("   INFO  Coolify is started.")
	<-ctx.Done()
	running.Wait()
	return nil
}

// handBack ends when Horizon has all jobs. A delayed job moves when it is due.
func handBack(ctx context.Context, _ []string) error {
	return service{[]string{binaries + "coolify-go-worker", "-hand-back"}, map[string]string{"COOLIFY_GO_ONLY": "false", "COOLIFY_GO_JOBS": ""}}.run(ctx, os.Environ())
}

// awaitStores waits for PostgreSQL and Redis. After a restart of the host, Docker starts all containers at once.
func awaitStores(ctx context.Context) error {
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	options, err := redis.ParseURL(os.Getenv("COOLIFY_CACHE_URL"))
	if err != nil {
		return err
	}
	cache := redis.NewClient(options)
	defer cache.Close()
	database, _ := url.Parse(os.Getenv("DATABASE_URL"))
	for _, store := range []struct {
		name string
		ping func(context.Context) error
	}{{"PostgreSQL at " + database.Host, db.PingContext}, {"Redis at " + options.Addr, func(ctx context.Context) error { return cache.Ping(ctx).Err() }}} {
		for attempt := 0; ; attempt++ {
			limited, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := store.ping(limited)
			cancel()
			if err == nil {
				break
			}
			if attempt%30 == 5 {
				fmt.Printf("   INFO  Waiting for %s.\n", store.name)
			}
			if !wait(ctx, time.Second) {
				return ctx.Err()
			}
		}
	}
	return nil
}

// supervise starts the service again when it ends, until ctx ends. Then the service has all the time that Docker gives.
func (s service) supervise(ctx context.Context, container []string) {
	for ctx.Err() == nil {
		err := s.run(ctx, container)
		if ctx.Err() == nil {
			fmt.Printf("   WARN  %s ended (%v). It starts again.\n", s.argv[0], err)
			wait(ctx, time.Second)
		}
	}
}

func (s service) run(ctx context.Context, container []string) error {
	settings, err := config.Environment(cmp.Or(os.Getenv("COOLIFY_ROOT"), "/var/www/html"), container)
	if err != nil {
		return err
	}
	command := exec.CommandContext(ctx, s.argv[0], s.argv[1:]...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	for name, value := range settings {
		if _, own := s.settings[name]; !own {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	for name, value := range s.settings {
		command.Env = append(command.Env, name+"="+value)
	}
	slices.Sort(command.Env)
	// The workers of an Nginx that was killed keep its port.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		return err
	}
	defer syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	return command.Wait()
}

// wait returns false when ctx ends first.
func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
