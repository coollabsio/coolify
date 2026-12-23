// Package notifications compares Coolify notification jobs using a captured
// transport. PHP retains the scheduler, channel configuration and live queue.
package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// TokenFailure contains the verified token metadata and configured instance URL.
// The caller resolves the recipient and enabled webhook. No bearer secret,
// webhook address or authorization header is needed for rendering.
type TokenFailure struct {
	TokenID, TeamID            int64
	Name, LastRequest, BaseURL string
	FailedRequests             int
}

type Webhook struct {
	teamID int64
	body   []byte
}

// Claim applies NotifyFailingApiToken's shared window to the initial job.
// Retry a failed delivery with the returned Webhook, without claiming again.
func (a TokenFailure) Claim(ctx context.Context, cache *redis.Client, prefix string) (*Webhook, error) {
	if a.TokenID <= 0 || a.TeamID <= 0 {
		return nil, nil
	}
	body, err := json.Marshal(map[string]any{
		"event":           "api_token_failing",
		"success":         false,
		"message":         fmt.Sprintf("API token '%s' sent %d failed requests in one minute. Coolify now answers its requests with 429 (Too Many Requests) until the failures stop.", a.Name, a.FailedRequests),
		"token_name":      a.Name,
		"failed_requests": a.FailedRequests,
		"last_request":    a.LastRequest,
		"url":             a.BaseURL + "/security/api-tokens",
	})
	if err != nil {
		return nil, err
	}
	key := prefix + "api-token-failing-notified:" + strconv.FormatInt(a.TokenID, 10)
	// Laravel's RedisStore serializes a boolean true as b:1;.
	claimed, err := cache.SetNX(ctx, key, "b:1;", 24*time.Hour).Result()
	if err != nil || !claimed {
		return nil, err
	}
	return &Webhook{teamID: a.TeamID, body: body}, nil
}

type Outcome int

const (
	Rejected Outcome = iota
	Delivered
	Retry
	ConfigurationFailure
)

// Deliver mirrors SendWebhookJob's response handling for a single attempt.
// Only configuration failures count towards disabling the channel. Never
// propagate provider errors or response bodies that can contain credentials.
func (w Webhook) Deliver(ctx context.Context, send func(context.Context, int64, []byte) (int, error)) Outcome {
	status, err := send(ctx, w.teamID, w.body)
	switch {
	case err != nil || status == 429 || status >= 500:
		return Retry
	case status >= 200 && status < 300:
		return Delivered
	case status == 401 || status == 403 || status == 404 || status == 410:
		return ConfigurationFailure
	default:
		return Rejected
	}
}
