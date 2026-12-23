package main

import (
	"net/http/httptest"
	"testing"
)

func TestFeedbackAllowsThreeRequestsEachMinute(t *testing.T) {
	a := &api{}
	send := func(ip string, now int64) (int, string) {
		w := httptest.NewRecorder()
		a.allowFeedback(t.Context(), w, ip, now)
		return w.Code, w.Header().Get("Retry-After")
	}
	for range 3 {
		if code, _ := send("192.0.2.1", 100); code != 200 {
			t.Fatalf("status %d before the limit", code)
		}
	}
	if code, wait := send("192.0.2.1", 110); code != 429 || wait != "50" {
		t.Fatalf("status %d, retry after %q", code, wait)
	}
	if code, _ := send("192.0.2.2", 110); code != 200 {
		t.Fatal("another address has its own counter")
	}
	if code, _ := send("192.0.2.1", 160); code != 200 {
		t.Fatal("the counter starts again after a minute")
	}
}
