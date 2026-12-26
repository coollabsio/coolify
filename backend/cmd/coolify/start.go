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
	"strconv"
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

func memoryLimit(fallback string) string {
	return cmp.Or(os.Getenv("COOLIFY_GO_MEMORY_LIMIT"), fallback)
}

// servers answer requests on each node.
func servers() []service {
	limit := memoryLimit("256MiB")
	return []service{
		{[]string{binaries + "coolify-go", "--port", "8081"}, map[string]string{"COOLIFY_GO_WEBHOOKS": "true", "COOLIFY_GO_MCP": "true", "GOMEMLIMIT": limit}},
		{[]string{binaries + "coolify-go-web"}, map[string]string{"COOLIFY_GO_WEB_LISTEN": "127.0.0.1:8082", "GOMEMLIMIT": limit}},
		{[]string{binaries + "coolify", "realtime"}, map[string]string{"GOMEMLIMIT": limit}},
		{[]string{binaries + "coolify", "terminal"}, map[string]string{"GOMEMLIMIT": limit}},
	}
}

// worker runs the jobs and the schedule. HORIZON_ENABLED and SCHEDULER_ENABLED give the nodes of Coolify Cloud different
// work. It reports false for a node with neither.
func worker() (service, bool) {
	jobs, schedule := config.Bool("HORIZON_ENABLED", true), config.Bool("SCHEDULER_ENABLED", true)
	s := service{[]string{binaries + "coolify-go-worker"}, map[string]string{
		"COOLIFY_GO_WORKER": "true", "COOLIFY_GO_SCHEDULER": strconv.FormatBool(schedule), "GOMEMLIMIT": memoryLimit("512MiB"),
		// "docker stop" kills the container after 10 seconds, and a stopped job needs time to store its result.
		"COOLIFY_GO_WORKER_GRACE": cmp.Or(os.Getenv("COOLIFY_GO_WORKER_GRACE"), "5"),
	}}
	if !jobs {
		fmt.Println("   INFO  The worker is disabled.")
		s.argv = append(s.argv, "-schedule")
	}
	if !schedule {
		fmt.Println("   INFO  The scheduler is disabled.")
	}
	return s, jobs || schedule
}

// start prepares the installation and runs all services. "--services" only runs them, for a development instance, which has
// its own seeders.
func start(ctx context.Context, args []string) error {
	prepare := !slices.Contains(args, "--services")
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

	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxIdleConns(0)
	if err := awaitStores(ctx, db); ctx.Err() != nil {
		return nil
	} else if err != nil {
		return err
	}
	// A failed step does not stop the start, so that people can sign in and find the reason.
	step := func(name string) {
		if !prepare {
			return
		}
		if err := (service{argv: []string{binaries + "coolify", name}}).run(ctx, container); err != nil && ctx.Err() == nil {
			fmt.Printf("   ERROR  coolify %s: %v\n", name, err)
		}
	}
	step("migrate")
	// The next steps can wait for other hosts, so people can use Coolify as soon as it has its settings. The worker starts
	// after all steps, because app:init ends the work of the last container.
	seeded := make(chan struct{})
	go func() {
		defer close(seeded)
		step("start:seeder")
	}()
	awaitSettings(ctx, db, seeded)
	for _, s := range servers() {
		running.Go(func() { s.supervise(ctx, container) })
	}
	<-seeded
	step("app:init")
	if s, ok := worker(); ok {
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
func awaitStores(ctx context.Context, db *sql.DB) error {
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

// awaitSettings waits until the seeder created the settings, which only a new installation does not have.
func awaitSettings(ctx context.Context, db *sql.DB, seeded <-chan struct{}) {
	for {
		var found bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM instance_settings WHERE id=0)").Scan(&found); err == nil && found {
			return
		}
		select {
		case <-seeded:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// supervise starts the service again when it ends, until ctx ends. It waits longer when the service cannot start. Then the service has all the time that Docker gives.
func (s service) supervise(ctx context.Context, container []string) {
	pause := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := s.run(ctx, container)
		if time.Since(started) > 10*time.Second {
			pause = time.Second
		}
		if ctx.Err() == nil {
			fmt.Printf("   WARN  %s ended (%v). It starts again.\n", s.argv[0], err)
			wait(ctx, pause)
			pause = min(2*pause, 30*time.Second)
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
