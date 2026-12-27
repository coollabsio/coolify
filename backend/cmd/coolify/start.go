package main

import (
	"cmp"
	"context"
	"database/sql"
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
}

// service is a program that must always run. It gets the settings of the installation and its own ones. The log shows its name.
type service struct {
	name     string
	argv     []string
	settings map[string]string
}

const binaries = "/usr/local/bin/"

// front answers with an error page while the services do not run, so it starts first and stops last.
var front = service{name: "nginx", argv: []string{"nginx", "-e", "stderr", "-g", "daemon off;"}}

func memoryLimit(fallback string) string {
	return cmp.Or(os.Getenv("COOLIFY_GO_MEMORY_LIMIT"), fallback)
}

// servers answer requests on each node.
func servers() []service {
	limit := memoryLimit("256MiB")
	return []service{
		{"api", []string{binaries + "coolify-go", "--port", "8081"}, map[string]string{"COOLIFY_GO_WEBHOOKS": "true", "COOLIFY_GO_MCP": "true", "GOMEMLIMIT": limit}},
		{"web", []string{binaries + "coolify-go-web"}, map[string]string{"COOLIFY_GO_WEB_LISTEN": "127.0.0.1:8082", "GOMEMLIMIT": limit}},
		{"realtime", []string{binaries + "coolify", "realtime"}, map[string]string{"GOMEMLIMIT": limit}},
		{"terminal", []string{binaries + "coolify", "terminal"}, map[string]string{"GOMEMLIMIT": limit}},
	}
}

// worker runs the jobs and the schedule. WORKER_ENABLED and SCHEDULER_ENABLED give the nodes of Coolify Cloud different
// work. It reports false for a node with neither.
func worker() (service, bool) {
	jobs, schedule := config.Bool(config.WorkerKey("ENABLED"), true), config.Bool("SCHEDULER_ENABLED", true)
	s := service{"worker", []string{binaries + "coolify-go-worker"}, map[string]string{
		"COOLIFY_GO_WORKER": "true", "COOLIFY_GO_SCHEDULER": strconv.FormatBool(schedule), "GOMEMLIMIT": memoryLimit("512MiB"),
		// "docker stop" kills the container after 10 seconds, and a stopped job needs time to store its result.
		"WORKER_GRACE": cmp.Or(os.Getenv("WORKER_GRACE"), "5"),
	}}
	if !jobs {
		say("start", "The worker is disabled.")
		s.argv = append(s.argv, "-schedule")
	}
	if !schedule {
		say("start", "The scheduler is disabled.")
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
	step := func(number int, title, name, command string) {
		if !prepare || ctx.Err() != nil {
			return
		}
		say("start", "Step %d of 3: %s", number, title)
		started := time.Now()
		err := (service{name: name, argv: []string{binaries + "coolify", command}}).run(ctx, container)
		if ctx.Err() != nil {
			return
		}
		took := time.Since(started).Round(time.Millisecond)
		if err != nil {
			say("start", "ERROR  Step %d of 3 failed after %s: coolify %s: %v", number, took, command, err)
			return
		}
		say("start", "Step %d of 3 is complete (%s)", number, took)
	}
	step(1, "Database migrations", "migrate", "migrate")
	// The next steps can wait for other hosts, so people can use Coolify as soon as it has its settings. The worker starts
	// after all steps, because app:init ends the work of the last container.
	seeded := make(chan struct{})
	go func() {
		defer close(seeded)
		step(2, "Default records and SSH keys", "seeder", "start:seeder")
	}()
	awaitSettings(ctx, db, seeded)
	for _, s := range servers() {
		running.Go(func() { s.supervise(ctx, container) })
	}
	<-seeded
	step(3, "Cleanup and checks", "init", "app:init")
	if s, ok := worker(); ok {
		running.Go(func() { s.supervise(ctx, container) })
	}
	say("start", "Coolify is started.")
	<-ctx.Done()
	running.Wait()
	return nil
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
				say("start", "Waiting for %s.", store.name)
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
			say("start", "WARN  %s ended (%v). It starts again.", s.name, err)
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
	lines, out, err := os.Pipe()
	if err != nil {
		return err
	}
	command.Stdout, command.Stderr = out, out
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
	err = command.Start()
	out.Close()
	if err != nil {
		lines.Close()
		return err
	}
	logged := make(chan struct{})
	go func() {
		defer close(logged)
		defer lines.Close()
		relay(s.name, lines)
	}()
	err = command.Wait()
	syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	// A process outside the group, such as a shared SSH connection, can keep the pipe open.
	select {
	case <-logged:
	case <-time.After(500 * time.Millisecond):
	}
	return err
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
