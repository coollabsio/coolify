package live

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"go.laravel.com/queue/redisqueue"
)

func TestStatusCountsTheJobsOfEachQueueAndHasNoNullLists(t *testing.T) {
	f := start(t, "all")
	ctx, driver, ready := t.Context(), redisqueue.New(f.Queue.Redis, 0), f.Queue.ReadyName("crons")
	read := func() string {
		t.Helper()
		status, err := Status(ctx, f.Queue)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	queues := func(inbox, crons, rest string) string {
		return `{"nodes":[],"queues":[{"name":"inbox",` + inbox + `},{"name":"high","waiting":0,"delayed":0,"running":0},{"name":"deployments","waiting":0,"delayed":0,"running":0},{"name":"crons",` + crons +
			`},{"name":"webhooks","waiting":0,"delayed":0,"running":0},{"name":"sentinel","waiting":0,"delayed":0,"running":0},{"name":"default","waiting":0,"delayed":0,"running":0},{"name":"maintenance","waiting":0,"delayed":0,"running":0}],` + rest + `}`
	}
	if got, want := read(), queues(`"waiting":0,"delayed":0,"running":0`, `"waiting":0,"delayed":0,"running":0`, `"queued_jobs":[],"delayed_jobs":[],"schedule":[]`); got != want {
		t.Fatalf("empty: %s", got)
	}

	f.push("ExampleJob")
	for _, delay := range []time.Duration{0, 0, 0, time.Hour, time.Hour} {
		if err := driver.Push(ctx, ready, []byte(`{}`), delay); err != nil {
			t.Fatal(err)
		}
	}
	if job, err := driver.Reserve(ctx, []string{ready}); job == nil || err != nil {
		t.Fatal(job, err)
	}
	// A due delayed job and a job of a dead worker wait again.
	for _, set := range []string{"delayed", "reserved"} {
		if err := f.Queue.Redis.ZAdd(ctx, "queues:{"+ready+"}:"+set, redis.Z{Score: 1, Member: "old " + set}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	next := int64(1_790_000_000)
	if err := PublishSchedule(ctx, f.Queue, []ScheduledEvent{{"App\\Jobs\\PullChangelog", "0 * * * *", "UTC", &next}, {"broken", "", "UTC", nil}}, time.Minute); err != nil {
		t.Fatal(err)
	}
	status, err := Status(ctx, f.Queue)
	if err != nil {
		t.Fatal(err)
	}
	if status.Queues[0] != (QueueSize{"inbox", 1, 0, 0}) || status.Queues[3] != (QueueSize{"crons", 4, 2, 1}) {
		t.Fatalf("got the queues %+v", status.Queues)
	}
	if len(status.QueuedJobs) != 5 || len(status.DelayedJobs) != 2 || status.DelayedJobs[0].Queue != "crons" || status.DelayedJobs[0].AvailableAt <= time.Now().Unix() {
		t.Fatalf("got the jobs %+v and later %+v", status.QueuedJobs, status.DelayedJobs)
	}
	if len(status.Schedule) != 2 || *status.Schedule[0].NextRunAt != next || status.Schedule[1].NextRunAt != nil {
		t.Fatalf("got the schedule %+v", status.Schedule)
	}
	if err := ForgetSchedule(ctx, f.Queue); err != nil {
		t.Fatal(err)
	}
	if status, err := Status(ctx, f.Queue); err != nil || len(status.Schedule) != 0 {
		t.Fatal("the schedule stays after the scheduler stopped", err)
	}
}
