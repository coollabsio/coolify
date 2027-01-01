package sentinelmetrics

import (
	"encoding/json"
	"testing"

	"app/internal/apiwrite"
)

func answered(resource bool, answers map[string]string) *Source {
	s := &Source{Resource: resource, prefetched: map[string]*string{}}
	for kind, text := range answers {
		s.prefetched[kind] = &text
	}
	return s
}

func metricsJSON(s *Source, minutes int, kinds ...string) (string, error) {
	out := apiwrite.M()
	for _, kind := range kinds {
		values, err := s.Metrics(kind, minutes)
		if err != nil {
			return "", err
		}
		out.Set(kind, values)
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}

// Captured rows follow ServerMetricsApiTest and ResourceMetricsApiTest. No
// credentials or SSH input are needed to exercise Sentinel data conversion.
func TestCapturedMetrics(t *testing.T) {
	captured := map[string]string{
		"cpu":     `[{"time":1787259000000,"percent":2.5}]`,
		"memory":  `[{"time":1787259000000,"used":52428800,"usedPercent":10.0}]`,
		"disk":    `[{"time":1000,"mount":"/","usedPercent":40},{"time":1000,"mount":"/boot","usedPercent":90},{"time":2000,"mount":"/","usedPercent":41}]`,
		"network": `[{"time":1000,"rxBytesPerSec":100,"txBytesPerSec":10}]`,
		"load":    `[{"time":1000,"load1":0.5,"load5":1,"load15":1.5}]`,
	}
	for _, tc := range []struct {
		types  []string
		server bool
		want   string
	}{
		{[]string{"cpu", "memory"}, false, `{"cpu":[[1787259000000,2.5]],"memory":[[1787259000000,50]]}`},
		{[]string{"memory", "disk", "load", "network"}, true, `{"memory":[[1787259000000,10]],"disk":{"/":[[1000,40],[2000,41]],"/boot":[[1000,90]]},"load":{"load1":[[1000,0.5]],"load5":[[1000,1]],"load15":[[1000,1.5]]},"network":{"rx":[[1000,100]],"tx":[[1000,10]]}}`},
	} {
		if got, err := metricsJSON(answered(!tc.server, captured), 10, tc.types...); err != nil || got != tc.want {
			t.Errorf("got %s, error %v", got, err)
		}
	}
}

func TestAveragePerMinute(t *testing.T) {
	s := answered(false, map[string]string{"cpu": `[{"time":161000,"percent":50},{"time":60999,"percent":20},{"time":61000,"percent":30}]`})
	if got, err := metricsJSON(s, 1441, "cpu"); err != nil || got != `{"cpu":[[60000,25],[120000,50]]}` {
		t.Fatalf("got %s, error %v", got, err)
	}
}

func TestSentinelErrorIsNoSeries(t *testing.T) {
	if _, err := metricsJSON(answered(false, map[string]string{"cpu": `{"error":"synthetic"}`}), 10, "cpu"); err != Refusal("synthetic") {
		t.Fatalf("unexpected error %v", err)
	}
}
