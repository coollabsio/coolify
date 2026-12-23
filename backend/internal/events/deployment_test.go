package events

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/pusher/pusher-http-go/v5"
)

// Record the body, never the signed query. No socket is opened.
type capture struct {
	t        *testing.T
	requests []map[string]any
	failAt   int
}

func (c *capture) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	if r.Method != "POST" || r.URL.Hostname() != "reverb.invalid" || r.URL.Path != "/apps/pilot/events" {
		c.t.Fatal("unexpected Reverb target")
	}
	var event map[string]any
	if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
		c.t.Fatal(err)
	}
	// The Go SDK sends channels:[name] where the PHP SDK sends channel:name.
	channels, ok := event["channels"].([]any)
	if !ok || len(channels) != 1 {
		c.t.Fatal("each update must target exactly one channel")
	}
	delete(event, "channels")
	event["channel"] = channels[0]
	c.requests = append(c.requests, event)
	status := 200
	if len(c.requests) == c.failAt {
		status = 503
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

func (c *capture) client() *pusher.Client {
	return &pusher.Client{AppID: "pilot", Host: "reverb.invalid", HTTPClient: &http.Client{Transport: c}}
}

func TestPHPDeploymentEvents(t *testing.T) {
	raw := os.Getenv("LARAVEL_GO_BROADCASTS")
	if raw == "" {
		t.Skip("requires LaravelGoEventTest.php")
	}
	var want []map[string]any
	if err := json.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	recorder := capture{t: t, failAt: 1}
	client := recorder.client()
	root, team := int64(0), int64(7)
	if BroadcastStatusChanged(client, &root, "root-deploy") == nil {
		t.Fatal("missing failed delivery result")
	}
	if err := BroadcastStatusChanged(client, &team, "team-deploy"); err != nil {
		t.Fatal(err)
	}
	if err := BroadcastStatusChanged(client, nil, "orphan-deploy"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(recorder.requests, want) {
		t.Fatalf("Reverb requests differ: got %v, want %v", recorder.requests, want)
	}
}

func TestFailedQueueHintStillRefreshesOnlyTheDeployment(t *testing.T) {
	recorder := capture{t: t, failAt: 1}
	team := int64(0)
	if BroadcastStatusChanged(recorder.client(), &team, "deploy-1") == nil {
		t.Fatal("failure not reported")
	}
	want := []map[string]any{
		{"channel": "private-team.0", "name": `App\Events\DeploymentQueueChanged`, "data": "[]"},
		{"channel": "private-deployment.deploy-1", "name": `App\Events\DeploymentLogUpdated`, "data": "[]"},
	}
	if !reflect.DeepEqual(recorder.requests, want) {
		t.Fatalf("got %v, want %v", recorder.requests, want)
	}
}

func TestInvalidDeploymentCannotPublish(t *testing.T) {
	recorder := capture{t: t}
	team := int64(3)
	for _, uuid := range []string{"", "deploy,other", "deploy/other", strings.Repeat("x", 201)} {
		if BroadcastStatusChanged(recorder.client(), &team, uuid) == nil || len(recorder.requests) != 0 {
			t.Fatal("invalid deployment accepted")
		}
	}
}
