package main

import (
	"crypto/rand"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func sharedLimits(t *testing.T) (*limits, *limits) {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("requires disposable Redis")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal("invalid TEST_REDIS_URL")
	}
	prefix := "limits:" + rand.Text() + ":"
	instance := func() *limits {
		client := redis.NewClient(opts)
		t.Cleanup(func() { client.Close() })
		return &limits{client: client, prefix: prefix}
	}
	return instance(), instance()
}

func TestSharedWindow(t *testing.T) {
	a, b := sharedLimits(t)
	ctx := t.Context()
	// Seed the existing PHP API limiter for user 17 with one second left.
	key := a.prefix + "76cfc1d2909727870e2f53026b4a4f93"
	if err := a.client.Set(ctx, key, 1, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := a.client.Set(ctx, key+":timer", 1001, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	if !a.allow(ctx, w, "user:17", 2, 1000) || w.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("expected last available request, got %v", w)
	}
	w = httptest.NewRecorder()
	if b.allow(ctx, w, "user:17", 2, 1000) || w.Code != 429 || w.Header().Get("Retry-After") != "1" || w.Header().Get("X-RateLimit-Reset") != "1001" {
		t.Fatalf("second process missed PHP limit: %v", w)
	}
	if got := a.client.Get(ctx, key).Val(); got != "2" {
		t.Fatalf("expected two consumed attempts, got %s", got)
	}
	if !b.allow(ctx, httptest.NewRecorder(), "ip:127.0.0.1", 2, 1000) {
		t.Fatal("unrelated address blocked")
	}
	ipkey := a.prefix + "a75f3f172bfb296f2e10cbfc6dfc1883"
	if a.client.Get(ctx, ipkey+":timer").Val() != "1060" || a.client.TTL(ctx, ipkey).Val() <= 0 {
		t.Fatal("missing IP expiry")
	}
}

func TestSharedFailureBlocks(t *testing.T) {
	a, b := sharedLimits(t)
	ctx := t.Context()
	const key = "ip:192.0.2.1"
	base := a.prefix + "api-failed-requests:" + key
	if a.record(ctx, key, 404, 2, 1000) {
		t.Fatal("blocked too early")
	}
	if got := a.client.Get(ctx, base).Val(); got != "1" {
		t.Fatalf("missing shared failed attempt: %q", got)
	}
	if !b.record(ctx, key, 401, 2, 1001) {
		t.Fatal("missing first block")
	}
	if a.client.Exists(ctx, base, base+":timer").Val() != 0 {
		t.Fatal("did not clear failure window")
	}
	w := httptest.NewRecorder()
	if !a.checkBlock(ctx, w, key, 1010) || w.Code != 429 || w.Header().Get("Retry-After") != "51" {
		t.Fatalf("second process missed block: %v", w)
	}
	if a.record(ctx, key, 403, 1, 1010) {
		t.Fatal("duplicate notification")
	}
	if !b.record(ctx, key, 403, 1, 1062) || a.client.Get(ctx, base+":blocked-until").Val() != "1362" {
		t.Fatal("did not escalate second block")
	}
	if ttl := a.client.TTL(ctx, base+":strikes").Val(); ttl <= 0 || ttl > time.Hour {
		t.Fatalf("unexpected strikes TTL: %s", ttl)
	}
}

func TestConcurrentSharedLimit(t *testing.T) {
	a, b := sharedLimits(t)
	var wg sync.WaitGroup
	var approved, blocks atomic.Int32
	for i := range 32 {
		l := []*limits{a, b}[i%2]
		wg.Go(func() {
			if l.allow(t.Context(), httptest.NewRecorder(), "user:8", 10, 1000) {
				approved.Add(1)
			}
			if l.record(t.Context(), "token:example", 403, 4, 1000) {
				blocks.Add(1)
			}
		})
	}
	wg.Wait()
	if approved.Load() != 10 || blocks.Load() != 1 {
		t.Fatalf("allowed %d, blocked %d", approved.Load(), blocks.Load())
	}
}

func TestUnavailableRedis(t *testing.T) {
	a, _ := sharedLimits(t)
	a.client.Close()
	w := httptest.NewRecorder()
	if a.allow(t.Context(), w, "user:1", 2, 1000) || w.Code != 503 {
		t.Fatal("unavailable Redis must fail closed")
	}
	w = httptest.NewRecorder()
	if !a.checkBlock(t.Context(), w, "ip:127.0.0.1", 1000) || w.Code != 503 {
		t.Fatal("failed block lookup must fail closed")
	}
}
