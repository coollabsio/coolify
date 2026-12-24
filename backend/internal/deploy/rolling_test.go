package deploy

import (
	"slices"
	"testing"
)

// The expected values are what the steps of ApplicationDeploymentJob give for the same output.
func TestProxyLabelsOfContainers(t *testing.T) {
	for _, c := range []struct {
		output      string
		same, retry []bool
	}{
		{`{"traefik.b":"2","traefik.a":"1","coolify.x":"y"}` + "\n" + `{"traefik.a":"1","traefik.b":"2","app":"other"}`, []bool{true, true}, []bool{false, false}},
		{`{"caddy_0":"x","traefik.http.middlewares.retry-0-app.retry.attempts":"2"}` + "\r\n" + `{"caddy_0":"x"}`, []bool{true, false}, []bool{true, false}},
		{"Error: No such object", []bool{true}, []bool{false}},
		{"", []bool{true}, []bool{false}},
		{`{"traefik.http.middlewares.retry-x.retry.initialinterval":"1"}`, []bool{true}, []bool{false}},
		// PHP breaks the line inside the first letter.
		{"{\"traefik.a\":\"Å\"}\n{\"traefik.a\":\"Ä\"}", []bool{true, true, false}, []bool{false, false, false}},
	} {
		var same, retry []bool
		labels := proxyLabels(c.output)
		for _, one := range labels {
			same, retry = append(same, one.text == labels[0].text), append(retry, one.retry)
		}
		if !slices.Equal(same, c.same) || !slices.Equal(retry, c.retry) {
			t.Errorf("%q: same %v, retry %v, want %v and %v", c.output, same, retry, c.same, c.retry)
		}
	}
}

func TestLastProbeOfTheHealthLog(t *testing.T) {
	for logs, want := range map[string]string{
		`[{"Output":"a","ExitCode":1},{"Output":"curl: (7)\n","ExitCode":7}]`: "Healthcheck logs: curl: (7)\n | Return code: 7",
		`[{"ExitCode":0,"Output":""}]`:                                        "Healthcheck logs: (no logs) | Return code: 0",
		`[{"Output":"x"}]`:                                                    "Healthcheck logs: x | Return code: (no return code)",
		`[{"Output":"0"}]`:                                                    "",
		`[{"ExitCode":null}]`:                                                 "",
		"[]":                                                                  "", "null": "", "": "", "broken": "",
	} {
		if got := lastProbe(logs); got != want {
			t.Errorf("lastProbe(%q) = %q, want %q", logs, got, want)
		}
	}
}
