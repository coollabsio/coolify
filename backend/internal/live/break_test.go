package live

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// link is a connection to Redis that a test can cut.
type link struct {
	net.Listener
	target string
	cut    atomic.Bool
	mu     sync.Mutex
	open   []net.Conn
}

func newLink(t *testing.T, target string) *link {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &link{Listener: listener, target: target}
	t.Cleanup(func() { l.Close(); l.set(true) })
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				client.Close()
				continue
			}
			l.mu.Lock()
			if l.cut.Load() {
				l.mu.Unlock()
				client.Close()
				server.Close()
				continue
			}
			l.open = append(l.open, client, server)
			l.mu.Unlock()
			go func() { io.Copy(server, client); server.Close() }()
			go func() { io.Copy(client, server); client.Close() }()
		}
	}()
	return l
}

func (l *link) set(cut bool) {
	l.cut.Store(cut)
	l.mu.Lock()
	defer l.mu.Unlock()
	if cut {
		for _, c := range l.open {
			c.Close()
		}
		l.open = nil
	}
}

func TestRunningJobKeepsItsLeaseAfterABreakOfRedis(t *testing.T) {
	f := start(t, "all")
	direct := f.Queue.Redis.(*redis.Client)
	l := newLink(t, direct.Options().Addr)
	options := *direct.Options()
	options.Addr = l.Addr().String()
	f.Redis = redis.NewClient(&options)
	f.Queue.Redis = f.Redis
	defer f.Redis.Close()

	var runs atomic.Int32
	started, finish, ended := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	define(t, "ExampleJob", func(ctx context.Context, _ *Deps, _ json.RawMessage) error {
		if runs.Add(1) == 1 {
			close(started)
		}
		select {
		case <-finish:
		case <-ctx.Done():
		}
		ended <- context.Cause(ctx)
		return context.Cause(ctx)
	}, Options{})
	oldBreak := afterBreak
	afterBreak = 200 * time.Millisecond
	t.Cleanup(func() { afterBreak = oldBreak })
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { f.Run(ctx); close(stopped) }()
	defer func() { stop(); <-stopped }()
	f.push("ExampleJob")
	<-started

	l.set(true)
	time.Sleep(500 * time.Millisecond) // A heartbeat and the queue reads fail.
	reserved := "queues:{" + f.Queue.ReadyName("default") + "}:reserved"
	id := direct.ZRange(t.Context(), reserved, 0, -1).Val()
	if len(id) != 1 {
		t.Fatal("no lease", id)
	}
	direct.ZAdd(t.Context(), reserved, redis.Z{Score: 1, Member: id[0]}) // As after a break of more than a minute.
	l.set(false)

	until(t, "the job renews its lease", func() bool {
		return direct.ZScore(t.Context(), reserved, id[0]).Val() > float64(time.Now().UnixMilli())
	})
	time.Sleep(afterBreak + 5*f.tick) // Now the free slot takes jobs again.
	close(finish)
	if err := <-ended; err != nil {
		t.Fatal("the job lost its lease:", err)
	}
	until(t, "the job ends", func() bool { return f.left() == 0 })
	if runs.Load() != 1 || len(f.failures()) != 0 {
		t.Fatal(runs.Load(), f.failures())
	}
}
