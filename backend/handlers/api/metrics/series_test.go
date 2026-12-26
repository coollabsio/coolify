package metrics

import (
	"encoding/json"
	"testing"
)

// Captured rows follow ServerMetricsApiTest and ResourceMetricsApiTest. No
// credentials or SSH input are needed to exercise Sentinel data conversion.
func TestCapturedMetrics(t *testing.T) {
	captured := map[string]json.RawMessage{
		"cpu":     json.RawMessage(`[{"time":1787259000000,"percent":2.5}]`),
		"memory":  json.RawMessage(`[{"time":1787259000000,"used":52428800,"usedPercent":10.0}]`),
		"disk":    json.RawMessage(`[{"time":1000,"mount":"/","usedPercent":40},{"time":1000,"mount":"/boot","usedPercent":90},{"time":2000,"mount":"/","usedPercent":41}]`),
		"network": json.RawMessage(`[{"time":1000,"rxBytesPerSec":100,"txBytesPerSec":10}]`),
		"load":    json.RawMessage(`[{"time":1000,"load1":0.5,"load5":1,"load15":1.5}]`),
	}
	for _, tc := range []struct {
		types  []string
		server bool
		want   string
	}{
		{[]string{"cpu", "memory"}, false, `{"cpu":[[1787259000000,2.5]],"memory":[[1787259000000,50]]}`},
		{[]string{"memory", "disk", "load", "network"}, true, `{"disk":{"/":[[1000,40],[2000,41]],"/boot":[[1000,90]]},"load":{"load1":[[1000,0.5]],"load15":[[1000,1.5]],"load5":[[1000,1]]},"memory":[[1787259000000,10]],"network":{"rx":[[1000,100]],"tx":[[1000,10]]}}`},
	} {
		payload, err := formatMetrics(window{minutes: 10, types: tc.types}, tc.server, captured)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(payload)
		if err != nil || string(got) != tc.want {
			t.Errorf("got %s, error %v", got, err)
		}
	}
}
func TestAveragePerMinute(t *testing.T) {
	raw := map[string]json.RawMessage{"cpu": json.RawMessage(`[{"time":161000,"percent":50},{"time":60999,"percent":20},{"time":61000,"percent":30}]`)}
	got, err := formatMetrics(window{minutes: 1441, types: []string{"cpu"}}, true, raw)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(got)
	if err != nil || string(payload) != `{"cpu":[[60000,25],[120000,50]]}` {
		t.Fatalf("got %s, error %v", payload, err)
	}
}

func TestMalformedSentinelMetrics(t *testing.T) {
	_, err := formatMetrics(window{minutes: 10, types: []string{"cpu"}}, true, map[string]json.RawMessage{"cpu": json.RawMessage(`{"error":"synthetic"}`)})
	if err == nil || err.Error() != "invalid Sentinel cpu history" {
		t.Fatal("unexpected Sentinel error or disclosure")
	}
}
