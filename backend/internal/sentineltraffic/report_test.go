package sentineltraffic

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTrafficCapture(t *testing.T) {
	const raw = `{
   "overview":{"requests":200,"status":{"s2xx":180,"s3xx":5,"s4xx":10,"s5xx":5},"latency":{"p95":45.2},"unique_visitors":32},
   "paths":[{"path":"/","app":"key","requests":10,"bytes_out":52},{"path":"/","app":"key","requests":5,"bytes_out":23}],
   "series":[{"bucket":2000,"requests":6},{"bucket":1000,"requests":4}],
   "breakdowns":{"ip":[{"value":"198.51.100.42","requests":60}],"useragent":[{"value":"ExampleBrowser","requests":55}],"unknown":[{"value":"unknown-field"}],
   "referer":[{"value":"https://www.example.test/path","requests":5},{"value":"example.test/other","requests":2}]}
 } `
	var capture trafficCapture
	if err := json.Unmarshal([]byte(raw), &capture); err != nil {
		t.Fatal(err)
	}
	report := formatTraffic("7d", false, []trafficCapture{capture})
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, unexpected := range []string{"198.51.100.42", "ExampleBrowser", "unknown-field"} {
		if strings.Contains(string(body), unexpected) {
			t.Fatal("unexpected traffic dimension")
		}
	}
	if report.Overview.ErrorRate != 7.5 || report.TopPaths[0].Requests != 15 || report.TopPaths[0].BytesOut != 75 || report.Series[0].Bucket != 1000 || report.Breakdowns["referer"][0].Requests != 7 {
		t.Fatalf("unexpected report: %s", body)
	}
	report = formatTraffic("24h", true, []trafficCapture{capture, capture})
	if report.Breakdowns["ip"][0].Requests != 120 || report.Breakdowns["useragent"][0].Requests != 110 || !*report.LatencyApproximate || !*report.UniquesApproximate || report.Series[0].Requests != 8 || report.Overview.Latency.P95 != 45.2 {
		t.Fatal("wrong aggregation")
	}
	capture.IPMode = "off"
	report = formatTraffic("24h", true, []trafficCapture{capture})
	if _, ok := report.Breakdowns["ip"]; ok {
		t.Fatal("IP data included when off")
	}
	if _, ok := report.Breakdowns["city"]; ok {
		t.Fatal("city data included when off")
	}
}
