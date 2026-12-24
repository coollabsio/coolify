// Command worker runs the Go jobs of internal/live. It never reads Horizon queues.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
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
	back := flag.Bool("hand-back", false, "give the jobs of the Go queues to PHP while no other Go worker runs; on Cloud this does not exit")
	end := flag.Bool("terminate", false, "tell the worker of this container to finish its running jobs without a time limit and restart, then exit")
	flag.Parse()
	if *end {
		if err := terminate(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(*drain, *once, *push, *tick, *back); err != nil {
		log.Fatal(err)
	}
}

func run(drain, once, push, tick, back bool) error {
	if push {
		return pushJob()
	}
	finish := onFinish()
	if enabled, err := strconv.ParseBool(os.Getenv("COOLIFY_GO_WORKER")); !back && (err != nil || !enabled) {
		return errors.New("the Go worker is off; set COOLIFY_GO_WORKER=true")
	}
	grace, err := live.Positive("COOLIFY_GO_WORKER_GRACE", 60)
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
	schedule := scheduler.Scheduler{Deps: deps, Grace: time.Duration(grace) * time.Second, Finish: finish}
	if tick {
		schedule.Tick(ctx)
		return nil
	}
	pools, err := live.PoolsFromEnv(deps.Instance.Cloud)
	if err != nil {
		return err
	}
	w := live.Worker{Deps: deps, Pools: pools, Scheduler: scheduler.Enabled(), Grace: time.Duration(grace) * time.Second, Finish: finish, Debug: os.Getenv("APP_ENV") == "testing"}
	if back {
		return w.Return(ctx)
	}
	if once {
		return w.Drain(ctx, 1)
	}
	if drain {
		return w.Drain(ctx, 0)
	}
	slots := 0
	for _, pool := range pools {
		slots += pool.Slots
	}
	log.Printf("Go worker started with %d slots in %d pools and %d jobs", slots, len(pools), len(live.Names()))
	var scheduling sync.WaitGroup
	if scheduler.Enabled() {
		log.Print("Go scheduler started")
		scheduling.Go(func() { schedule.Run(ctx) })
	}
	w.Run(ctx)
	scheduling.Wait()
	return nil
}

// onFinish returns a channel that SIGUSR1 closes. SIGTERM comes from "docker stop", which kills the container after its
// own limit, so only this signal can mean "without a limit".
func onFinish() <-chan struct{} {
	signals, finish := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(signals, syscall.SIGUSR1)
	go func() {
		<-signals
		log.Print("Go worker takes no new job and stops after its running jobs")
		close(finish)
	}()
	return finish
}

const service = "/run/service/coolify-go-worker"

// terminate is horizon:terminate for the worker that s6 runs in this container. s6 starts it again. It needs no settings.
func terminate() error {
	out, err := exec.Command("/command/s6-svstat", "-o", "pid", service).Output()
	if err != nil {
		return errors.New("cannot find the Go worker; run this command in the Coolify container")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 0 {
		return errors.New("the Go worker does not run")
	}
	// The service is a shell, PHP or "sleep" while the worker is off or starts.
	if program, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err != nil || filepath.Base(program) != filepath.Base(service) {
		return errors.New("the Go worker is off or starts now")
	}
	if err := syscall.Kill(pid, syscall.SIGUSR1); err != nil {
		return errors.New("cannot signal the Go worker")
	}
	fmt.Println("The Go worker takes no new job. It restarts when its running jobs have ended.")
	return nil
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
