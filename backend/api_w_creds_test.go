package main

import (
	"net/http/httptest"
	"testing"
)

func TestTokenExchangeAllowsThirtyRequestsEachMinute(t *testing.T) {
	l := &limits{}
	send := func(ip string, now int64) (int, string, string) {
		w := httptest.NewRecorder()
		l.allowExchange(t.Context(), w, ip, now)
		return w.Code, w.Header().Get("X-RateLimit-Remaining"), w.Header().Get("Retry-After")
	}
	for range 29 {
		send("192.0.2.1", 100)
	}
	if code, left, _ := send("192.0.2.1", 100); code != 200 || left != "0" {
		t.Fatalf("status %d with %q requests left for request 30", code, left)
	}
	if code, _, wait := send("192.0.2.1", 110); code != 429 || wait != "50" {
		t.Fatalf("status %d, retry after %q", code, wait)
	}
	if code, _, _ := send("192.0.2.2", 110); code != 200 {
		t.Fatal("another address has its own counter")
	}
	if code, _, _ := send("192.0.2.1", 160); code != 200 {
		t.Fatal("the counter starts again after a minute")
	}
}
