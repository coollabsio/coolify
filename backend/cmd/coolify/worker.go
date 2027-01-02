package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"app/internal/config"
	"app/internal/handoff"
	"app/internal/horizon"
	"app/internal/live"
	"app/internal/nophp"
	"app/internal/scheduler"
)

func init() {
	register("worker", "Runs the jobs and the schedule. With an option it does one task and ends: worker --help", runWorker)
}

// runWorker needs the environment that "coolify start" prepares. It reads the queues of Horizon only on an installation without PHP.
func runWorker(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("worker", flag.ContinueOnError)
	drain := flags.Bool("drain", false, "run the jobs that are ready now, then exit")
	once := flags.Bool("once", false, "run one attempt of the next ready job, then exit")
	take := flags.Bool("import", false, "take the jobs that PHP left in the queues of Horizon, then exit")
	push := flags.Bool("push", false, "queue one JSON job from stdin, then exit")
	tick := flags.Bool("tick", false, "start the events of the schedule that are due now, then exit")
	only := flags.Bool("schedule", false, "run only the schedule, for a node whose jobs run on other nodes")
	if err := flags.Parse(args); err != nil {
		return err
	}
	return work(ctx, *drain, *once, *push, *tick, *take, *only)
}

func work(ctx context.Context, drain, once, push, tick, take, only bool) error {
	s, err := config.Use("worker")
	if err != nil {
		return err
	}
	if push {
		return pushJob()
	}
	finish := onFinish()
	if !s.Worker.On {
		return errors.New("the Go worker is off; set COOLIFY_GO_WORKER=true")
	}
	grace := time.Duration(cmp.Or(s.Worker.Grace, 60)) * time.Second
	deps, err := live.FromEnv()
	if err != nil {
		return err
	}
	defer deps.Close()
	if take {
		_, err := horizon.Import(ctx, deps)
		return err
	}
	schedule := scheduler.Scheduler{Deps: deps, Grace: grace, Finish: finish}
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
	w := live.Worker{Deps: deps, Pools: pools, Scheduler: s.Scheduler.On, Grace: grace, Finish: finish, Debug: s.App.Env == "testing"}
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
	if s.Scheduler.On {
		log.Print("Go scheduler started")
		scheduling.Go(func() { schedule.Run(ctx) })
	}
	w.Run(ctx)
	stopFollowing() // After worker:terminate, ctx has not ended.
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
