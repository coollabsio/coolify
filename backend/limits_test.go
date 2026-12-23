package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFixedWindow(t *testing.T) {
	var l limits
	now := time.Unix(1000, 0)
	for i, delta := range []int64{0, 30, 59, 60} {
		w := httptest.NewRecorder()
		ok := l.allow(t.Context(), w, "user:1", 2, now.Unix()+delta)
		if ok != (i != 2) {
			t.Fatalf("request at %ds, allowed=%v", delta, ok)
		}
		if !ok && (w.Code != 429 || w.Header().Get("Retry-After") != "1" || w.Header().Get("X-RateLimit-Remaining") != "0") {
			t.Fatalf("unexpected throttle %v", w)
		}
	}
}

func TestFailureBlocks(t *testing.T) {
	var l limits
	now := int64(10000)
	for _, wait := range []int64{60, 300, 900, 900} {
		l.record(t.Context(), "token", http.StatusNotFound, 1, now)
		if l.blocked("token", now) != 0 {
			t.Fatal("authenticated not-found counted")
		}
		l.record(t.Context(), "token", http.StatusForbidden, 1, now)
		if l.blocked("token", now) != wait || l.blocked("other", now) != 0 {
			t.Fatal("wrong duration or client")
		}
		now += wait
		if l.blocked("token", now) != 0 {
			t.Fatal("block did not expire")
		}
	}
	l.record(t.Context(), "ip:1", 404, 1, now)
	if l.blocked("ip:1", now) != 60 {
		t.Fatal("anonymous not-found not counted")
	}
}
