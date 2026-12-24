// Command worker runs the Go jobs of internal/live. It never reads Horizon queues.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/scheduler"
)

func main() {
	drain := flag.Bool("drain", false, "run the jobs that are ready now, then exit")
	once := flag.Bool("once", false, "run one attempt of the next ready job, then exit")
	push := flag.Bool("push", false, "queue one JSON job from stdin, then exit")
	tick := flag.Bool("tick", false, "start the events of the schedule that are due now, then exit")
	back := flag.Bool("hand-back", false, "give the jobs of the Go queue to PHP, then exit")
	flag.Parse()
	if err := run(*drain, *once, *push, *tick, *back); err != nil {
		log.Fatal(err)
	}
}

func run(drain, once, push, tick, back bool) error {
	if push {
		return pushJob()
	}
	if enabled, err := strconv.ParseBool(os.Getenv("COOLIFY_GO_WORKER")); !back && (err != nil || !enabled) {
		return errors.New("the Go worker is off; set COOLIFY_GO_WORKER=true")
	}
	concurrency, err := positive("COOLIFY_GO_WORKER_CONCURRENCY", 4)
	if err != nil {
		return err
	}
	grace, err := positive("COOLIFY_GO_WORKER_GRACE", 60)
	if err != nil {
		return err
	}
	deps, err := live.FromEnv()
	if err != nil {
		return err
	}
	defer deps.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	schedule := scheduler.Scheduler{Deps: deps, Grace: time.Duration(grace) * time.Second}
	if tick {
		schedule.Tick(ctx)
		return nil
	}
	w := live.Worker{Deps: deps, Concurrency: concurrency, Grace: time.Duration(grace) * time.Second, Debug: os.Getenv("APP_ENV") == "testing"}
	if back {
		return w.Return(ctx)
	}
	if once {
		return w.Drain(ctx, 1)
	}
	if drain {
		return w.Drain(ctx, 0)
	}
	log.Printf("Go worker started with %d slots and %d jobs", concurrency, len(live.Names()))
	var scheduling sync.WaitGroup
	if scheduler.Enabled() {
		log.Print("Go scheduler started")
		scheduling.Go(func() { schedule.Run(ctx) })
	}
	w.Run(ctx)
	scheduling.Wait()
	return nil
}

func positive(key string, fallback int) (int, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, errors.New(key + " must be a positive number")
	}
	return n, nil
}

// pushJob reads {"class","args","queue","delay"}, with the delay in seconds.
func pushJob() error {
	var in struct {
		Class, Queue string
		Args         handoff.Args
		Delay        int
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return errors.New("invalid job on stdin")
	}
	q, err := handoff.FromEnv()
	if err != nil {
		return err
	}
	defer q.Redis.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return q.Push(ctx, handoff.Job{Class: in.Class, Args: in.Args, Queue: in.Queue, Delay: time.Duration(in.Delay) * time.Second})
}
