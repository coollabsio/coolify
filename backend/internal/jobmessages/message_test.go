package jobmessages

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"app/internal/notifications"
)

func TestFakePHPDeliveries(t *testing.T) {
	if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
		t.Skip("requires Composer dependencies")
	}
	cmd := exec.Command("php", "backend/internal/jobmessages/testdata/capture.php")
	cmd.Dir = "../../.."
	cmd.Env = append(os.Environ(), "APP_ENV=testing", "APP_DEBUG=false", "CACHE_DRIVER=array", "DB_CONNECTION=testing", "LOG_CHANNEL=null")
	php, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var want []any
	if err := json.Unmarshal(php, &want); err != nil || len(want) != 9 {
		t.Fatal("missing captured PHP requests")
	}

	label := "Visit"
	priority := 5
	m := message{
		Title: "Title", Body: "Body", Level: "warning",
		Buttons: []button{{URL: "http://localhost/one"}, {&label, "https://example.com/two"}},
		AppName: "Coolify", AppURL: "https://coolify.example.com", Topic: "updates", Priority: &priority,
		Version: "4.0", Timestamp: 1750000000, DiscordColor: 42, Critical: true, Fields: []field{{"Project", "demo", false}},
		ChatID: " 123 ", ThreadID: "99", Payload: json.RawMessage(`{"event":"test"}`),
	}
	var requests []request
	for _, tc := range []struct{ channel, endpoint string }{
		{"Discord", "https://example.com/hook"},
		{"Gotify", "https://example.com/hook/"},
		{"Ntfy", "https://example.com/hook/"},
		{"Pushover", ""},
		{"Slack", "https://hooks.slack.com/services/fixture"},
		{"Slack", "https://example.com/hook"},
		{"Telegram", ""},
		{"Webhook", "https://example.com/hook"},
	} {
		m.Endpoint = tc.endpoint
		auth := credentials{token: "fixture", user: "recipient", authorization: "Bearer fixture"}
		script := attempt{First: response{Status: 200}}
		if tc.channel == "Telegram" {
			auth.token = " fixture "
			script = attempt{First: response{Status: 400, Description: "Bad Request: BUTTON_URL_INVALID"}, Fallback: response{Status: 200}}
		}
		capture, outcome, err := m.capture(tc.channel, auth, script)
		if err != nil || outcome != notifications.Delivered {
			t.Fatalf("%s delivery failed", tc.channel)
		}
		requests = append(requests, capture...)
	}
	// Compare actual JSON values, not key ordering. Never log the payload.
	gotBytes, err := json.Marshal(requests)
	var got []any
	if err != nil || json.Unmarshal(gotBytes, &got) != nil || len(got) != len(want) {
		t.Fatal("wrong number of posts")
	}
	for i := range got {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("request %d differs from PHP", i)
		}
	}
}

func TestChannelFailurePolicy(t *testing.T) {
	for _, tc := range []struct {
		channel string
		reply   response
		want    notifications.Outcome
	}{
		{"Discord", response{Status: 404}, notifications.ConfigurationFailure},
		{"Discord", response{Status: 410}, notifications.Rejected},
		{"Slack", response{Status: 410}, notifications.ConfigurationFailure},
		{"Slack", response{Status: 401}, notifications.Rejected},
		{"Telegram", response{Status: 400, Description: "Bad Request: CHAT NOT FOUND"}, notifications.ConfigurationFailure},
		{"Telegram", response{Status: 400, Description: "Bad Request: invalid entity"}, notifications.Rejected},
		{"Pushover", response{Status: 400, Token: "invalid"}, notifications.ConfigurationFailure},
		{"Pushover", response{Status: 400, User: "invalid"}, notifications.ConfigurationFailure},
		{"Pushover", response{Status: 401}, notifications.Rejected},
		{"Gotify", response{Status: 410}, notifications.ConfigurationFailure},
		{"Webhook", response{Status: 403}, notifications.ConfigurationFailure},
		{"Ntfy", response{Status: 404}, notifications.Retry},
		{"Webhook", response{Status: 400}, notifications.Rejected},
	} {
		if got := tc.reply.classify(tc.channel); got != tc.want {
			t.Errorf("wrong handling for %s %d", tc.channel, tc.reply.Status)
		}
		for _, status := range []int{0, 429, 500, 503} {
			if (response{Status: status}).classify(tc.channel) != notifications.Retry {
				t.Errorf("no retry for %s %d", tc.channel, status)
			}
		}
	}
	m := message{Buttons: []button{{URL: "https://example.com"}}}
	captured, outcome, err := m.capture("Telegram", credentials{}, attempt{First: response{Status: 400, Description: "button URL invalid"}, Fallback: response{Status: 429}})
	if err != nil || len(captured) != 2 || outcome != notifications.Retry {
		t.Fatal("failed fallback must retry the job")
	}
}

func TestNtfyLimitsAndAuth(t *testing.T) {
	m := message{Endpoint: "https://example.com/", Body: strings.Repeat("界", 1400), Buttons: []button{{}, {URL: "one"}, {URL: "two"}, {URL: "three"}, {URL: "four"}}}
	r, err := m.render("Ntfy", credentials{user: "test", password: "test"})
	if err != nil || r.Headers["Authorization"] != "Basic dGVzdDp0ZXN0" {
		t.Fatal("missing basic authorization")
	}
	payload := r.Body.(body)
	text := payload["message"].(string)
	if !utf8.ValidString(text) || text != strings.Repeat("界", 1332)+"…" || len(payload["actions"].([]body)) != 3 {
		t.Fatal("unexpected ntfy truncation")
	}
	r, err = m.render("Ntfy", credentials{token: "fixture", user: "test", password: "test"})
	if err != nil || r.Headers["Authorization"] != "Bearer fixture" {
		t.Fatal("token must take precedence")
	}
}

func TestOnlySyntheticEndpoints(t *testing.T) {
	for _, endpoint := range []string{"http://127.0.0.1/", "https://example.com.invalid", "https://user@example.com", "https://other.invalid", "file:///example.com", ""} {
		m := message{Endpoint: endpoint}
		req, result, err := m.capture("Discord", credentials{}, attempt{First: response{Status: 200}})
		if len(req) != 0 || err != nil || result != notifications.Rejected {
			t.Fatal("non-fixture endpoint accepted")
		}
	}
}
