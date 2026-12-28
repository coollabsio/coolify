package scheduler

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"log"
	"sync"
	"time"

	"app/internal/downtime"
	"app/internal/live"
	"app/internal/remote"
	"github.com/redis/go-redis/v9"
)

const (
	publishedFor = 70 * time.Second // A little longer than a minute, so the Workers page keeps the schedule between two ticks.
	oneServerFor = time.Hour
)

// Scheduler starts the events of each minute.
type Scheduler struct {
	*live.Deps
	Grace  time.Duration   // How long running events may continue after shutdown starts.
	Finish <-chan struct{} // As in live.Worker: when it is closed, no new event starts and the running ones have no limit.
}

func (s *Scheduler) cache() remote.RedisCache {
	locks, _ := s.Queue.Redis.(*redis.Client)
	return remote.RedisCache{Values: s.Redis, Locks: locks, Prefix: s.CachePrefix}
}

// Run works until ctx ends or Finish is closed. Like schedule:work, a slow minute does not delay the next one, and
// a missed minute does not run later. Backups and tasks find their missed runs themselves.
func (s *Scheduler) Run(ctx context.Context) {
	ctx, running, release := live.Lifetimes(ctx, s.Finish, s.Grace)
	defer release()
	if _, err := s.load(ctx); err != nil {
		log.Print("scheduler: cannot read the instance settings")
	}
	var ticks sync.WaitGroup
	for {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			clearing, cancel := context.WithTimeout(running, 5*time.Second)
			defer cancel()
			if live.ForgetSchedule(clearing, s.Queue) != nil {
				log.Print("scheduler: cannot remove the schedule from the Workers page")
			}
			ticks.Wait()
			return
		case <-time.After(time.Until(next)):
			ticks.Go(func() { s.Tick(running) })
		}
	}
}

// load returns the events for the current settings, and shows them on the Workers page.
func (s *Scheduler) load(ctx context.Context) ([]event, error) {
	settings, err := loadSettings(ctx, s.Deps)
	if err != nil {
		return nil, err
	}
	list := events(s.Deps, settings)
	if live.PublishSchedule(ctx, s.Queue, describeAll(list, s.Now()), publishedFor) != nil {
		log.Print("scheduler: cannot show the schedule on the Workers page")
	}
	return list, nil
}

// Tick runs the events that are due now. PHP and Go use the same locks, so an event for one server runs once for each
// minute, also while both start it.
func (s *Scheduler) Tick(ctx context.Context) {
	now := s.Now().UTC()
	if n, err := s.Redis.Exists(ctx, s.CachePrefix+downtime.Key).Result(); err != nil || n > 0 {
		return
	}
	list, err := s.load(ctx)
	if err != nil {
		log.Print("scheduler: cannot read the instance settings")
		return
	}
	var background sync.WaitGroup
	defer background.Wait()
	for _, e := range due(list, now) {
		if e.background {
			background.Go(func() { s.start(ctx, e, now) })
		} else {
			s.start(ctx, e, now)
		}
	}
}

func (s *Scheduler) start(ctx context.Context, e event, now time.Time) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("scheduler: %s panicked: %v", e.name, p)
		}
	}()
	sum := sha1.Sum([]byte(e.name))
	lock := "framework/schedule-" + hex.EncodeToString(sum[:])
	if e.oneServer {
		// The lock stays, so that a slower server does not run the same minute again.
		if _, ok, err := s.cache().Lock(ctx, lock+now.Format("1504"), oneServerFor); err != nil {
			log.Printf("scheduler: cannot lock %s", e.name)
			return
		} else if !ok {
			return
		}
	}
	if e.overlap > 0 {
		release, ok, err := s.cache().Lock(ctx, lock, e.overlap)
		if err != nil {
			log.Printf("scheduler: cannot lock %s", e.name)
		}
		if err != nil || !ok {
			return
		}
		defer release()
	}
	if err := e.run(ctx, s.Deps); err != nil {
		log.Printf("scheduler: %s failed", e.name)
	}
}
