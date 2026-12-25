// Command worker runs the Go jobs of internal/live. It reads the queues of Horizon only on an installation without PHP.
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
	"app/internal/horizon"
	"app/internal/live"
	"app/internal/nophp"
	"app/internal/scheduler"
)

func main() {
	drain := flag.Bool("drain", false, "run the jobs that are ready now, then exit")
	once := flag.Bool("once", false, "run one attempt of the next ready job, then exit")
	take := flag.Bool("import", false, "take the jobs that PHP left in the queues of Horizon, then exit")
	push := flag.Bool("push", false, "queue one JSON job from stdin, then exit")
	tick := flag.Bool("tick", false, "start the events of the schedule that are due now, then exit")
	back := flag.Bool("hand-back", false, "give the jobs of the Go queues to PHP while no other Go worker runs; on Cloud this does not exit")
	only := flag.Bool("schedule", false, "run only the schedule, for a node whose jobs run on other nodes")
	end := flag.Bool("terminate", false, "tell the worker of this container to finish its running jobs without a time limit and restart, then exit")
	flag.Parse()
	if *end {
		if err := live.Terminate(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(*drain, *once, *push, *tick, *back, *take, *only); err != nil {
		log.Fatal(err)
	}
}

func run(drain, once, push, tick, back, take, only bool) error {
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
	if take {
		_, err := horizon.Import(ctx, deps)
		return err
	}
	schedule := scheduler.Scheduler{Deps: deps, Grace: time.Duration(grace) * time.Second, Finish: finish}
	if tick {
		schedule.Tick(ctx)
		return nil
	}
	if only {
		log.Print("Go scheduler started without a worker")
		schedule.Run(ctx)
		return nil
	}
	pools, err := live.PoolsFromEnv(deps.Instance.Cloud)
	if err != nil {
		return err
	}
	w := live.Worker{Deps: deps, Pools: pools, Scheduler: scheduler.Enabled(), Grace: time.Duration(grace) * time.Second, Finish: finish, Debug: os.Getenv("APP_ENV") == "testing"}
	if back {
		if nophp.On() {
			return errors.New("this installation has no PHP to give the jobs to")
		}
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
	following, stopFollowing := context.WithCancel(ctx)
	defer stopFollowing()
	if nophp.On() {
		scheduling.Go(func() { horizon.Follow(following, deps) })
	}
	if scheduler.Enabled() {
		log.Print("Go scheduler started")
		scheduling.Go(func() { schedule.Run(ctx) })
	}
	w.Run(ctx)
	stopFollowing() // After -terminate, ctx has not ended.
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
