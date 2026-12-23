package main

import (
	"testing"
	"time"
)

func TestNearestRank(t *testing.T) {
	var data []time.Duration
	for i := 1; i <= 101; i++ {
		data = append(data, time.Duration(i)*time.Millisecond)
	}
	if percentile(data, 95) != 96*time.Millisecond || percentile(data, 99) != 100*time.Millisecond || percentile(data[:1], 99) != time.Millisecond {
		t.Fatal("wrong tail latency")
	}
}

func TestParity(t *testing.T) {
	original := []byte(`[{"id":123,"name":"A","description":null}]`)
	for _, tt := range []struct {
		body  string
		equal bool
	}{
		{`[{"name":"A","description":null,"id":123}]`, true},
		{`[{"id":123,"name":"A"}]`, false},
		{`[{"id":"123","name":"A","description":null}]`, false},
		{`[{"id":124,"name":"A","description":null}]`, false},
	} {
		if equivalent(original, []byte(tt.body)) != tt.equal {
			t.Errorf("unexpected comparison for %s", tt.body)
		}
	}
}
