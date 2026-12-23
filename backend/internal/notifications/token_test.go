package notifications

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func cache(t *testing.T) *redis.Client {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("requires disposable Redis")
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal("invalid TEST_REDIS_URL")
	}
	client := redis.NewClient(options)
	t.Cleanup(func() { client.Close() })
	return client
}

// The PHP test provides the actual queued webhook payload and one occupied
// daily key. It checks the second key after Go claims it.
func TestPHPTokenWebhook(t *testing.T) {
	fixture := os.Getenv("LARAVEL_GO_TOKEN_ALERT")
	if fixture == "" {
		t.Skip("requires LaravelGoNotificationTest")
	}
	var f struct {
		Prefix     string
		PHPTokenID int64
		Alert      TokenFailure
		Payload    map[string]any
	}
	if json.Unmarshal([]byte(fixture), &f) != nil || f.Prefix == "" || f.Alert.TokenID == 0 || f.PHPTokenID == 0 {
		t.Fatal("invalid alert fixture")
	}
	client := cache(t)
	duplicate := f.Alert
	duplicate.TokenID = f.PHPTokenID
	if job, err := duplicate.Claim(t.Context(), client, f.Prefix); err != nil || job != nil {
		t.Fatal("did not honor PHP's daily marker")
	}
	job, err := f.Alert.Claim(t.Context(), client, f.Prefix)
	if err != nil || job == nil {
		t.Fatal("missing webhook")
	}
	var got map[string]any
	result := job.Deliver(t.Context(), func(_ context.Context, teamID int64, body []byte) (int, error) {
		if teamID != f.Alert.TeamID || json.Unmarshal(body, &got) != nil {
			t.Fatal("wrong recipient or invalid JSON")
		}
		return 204, nil
	})
	if result != Delivered || !reflect.DeepEqual(got, f.Payload) {
		t.Fatal("captured webhook differs from SendWebhookJob payload")
	}
}

func TestOneWebhookPerDay(t *testing.T) {
	client := cache(t)
	prefix := "notify:" + rand.Text() + ":"
	alert := TokenFailure{TokenID: 17, TeamID: 3, Name: "test", FailedRequests: 30, LastRequest: "GET /api/v1/version → 401", BaseURL: "https://coolify.invalid"}
	key := prefix + "api-token-failing-notified:17"
	ctx := t.Context()
	var jobs atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			job, err := alert.Claim(ctx, client, prefix)
			if err != nil {
				t.Error(err)
			}
			if job != nil {
				jobs.Add(1)
			}
		})
	}
	wg.Wait()
	if jobs.Load() != 1 {
		t.Fatalf("got %d independent jobs", jobs.Load())
	}
	if ttl, err := client.TTL(ctx, key).Result(); err != nil || ttl > 24*time.Hour || ttl < 24*time.Hour-time.Minute {
		t.Fatalf("invalid daily window %v", ttl)
	}
	if err := client.Expire(ctx, key, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if job, err := alert.Claim(ctx, client, prefix); err != nil || job == nil {
		t.Fatal("expired window still blocked")
	}
	alert.TeamID = 0
	alert.TokenID = 18
	if job, err := alert.Claim(ctx, client, prefix); err != nil || job != nil {
		t.Fatal("PHP skips token without a nonzero team")
	}
	alert.TeamID = 3
	client.Close()
	if job, err := alert.Claim(ctx, client, prefix); err == nil || job != nil {
		t.Fatal("duplicate check failed open")
	}
}

func TestRetryUsesOriginalWebhook(t *testing.T) {
	job := Webhook{teamID: 3, body: []byte(`{"event":"api_token_failing"}`)}
	for _, tc := range []struct {
		status int
		want   Outcome
	}{{0, Retry}, {429, Retry}, {503, Retry}, {401, ConfigurationFailure}, {403, ConfigurationFailure}, {404, ConfigurationFailure}, {410, ConfigurationFailure}, {422, Rejected}, {204, Delivered}} {
		result := job.Deliver(t.Context(), func(_ context.Context, teamID int64, body []byte) (int, error) {
			if teamID != 3 || string(body) != `{"event":"api_token_failing"}` {
				t.Fatal("retry changed webhook")
			}
			if tc.status == 0 {
				return 0, errors.New("transport failed")
			}
			return tc.status, nil
		})
		if result != tc.want {
			t.Errorf("status %d got %v, want %v", tc.status, result, tc.want)
		}
	}
}
