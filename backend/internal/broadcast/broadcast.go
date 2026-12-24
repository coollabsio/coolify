// Package broadcast sends the events in app/Events to Reverb, which tells the open pages about a change.
package broadcast

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/outbound"
)

// event is one message on one private channel.
type event struct {
	channel string // Empty means that nobody gets the event.
	data    any
}

// send posts an event with the signature of the Pusher protocol, like PusherBroadcaster.
func send(ctx context.Context, d *live.Deps, class string, e event) error {
	if e.channel == "" {
		return nil
	}
	data, err := apiwrite.Encode(e.data)
	if err != nil {
		return err
	}
	body, err := apiwrite.Encode(apiwrite.M("name", class, "data", string(data), "channel", "private-"+e.channel))
	if err != nil {
		return err
	}
	digest := md5.Sum(body)
	path := "/apps/" + env("PUSHER_APP_ID", "coolify") + "/events"
	query := url.Values{
		"auth_key": {env("PUSHER_APP_KEY", "coolify")}, "auth_timestamp": {fmt.Sprint(time.Now().Unix())}, "auth_version": {"1.0"},
		"body_md5": {hex.EncodeToString(digest[:])},
	}
	// Reverb signs the values without URL escapes. They come from the configuration of the instance.
	signed, _ := url.QueryUnescape(query.Encode())
	mac := hmac.New(sha256.New, []byte(env("PUSHER_APP_SECRET", "coolify")))
	mac.Write([]byte("POST\n" + path + "\n" + signed))
	query.Set("auth_signature", hex.EncodeToString(mac.Sum(nil)))

	response, err := d.HTTP.Do(ctx, outbound.Request{
		Method: http.MethodPost, URL: address() + path, Query: query, Body: body, Redirects: outbound.NoRedirects,
		Header: map[string]string{"Content-Type": "application/json", "X-Pusher-Library": "coolify-go"},
	})
	if err != nil {
		return fmt.Errorf("cannot reach Reverb: %w", err)
	}
	if response.Status != http.StatusOK {
		return fmt.Errorf("Reverb refused %s with status %d", class, response.Status)
	}
	return nil
}

// address is where Reverb listens of Reverb inside of the container. The former coolify-realtime container is gone.
func address() string {
	host := env("PUSHER_BACKEND_HOST", "")
	if strings.TrimSpace(host) == "" || host == "coolify-realtime" {
		host = "127.0.0.1"
	}
	return env("PUSHER_BACKEND_SCHEME", "http") + "://" + host + ":" + env("PUSHER_BACKEND_PORT", "6001")
}

func env(name, fallback string) string {
	if value, found := os.LookupEnv(name); found {
		return value
	}
	return fallback
}

func init() {
	for name, build := range events {
		class := `App\Events\` + name
		live.RegisterEvent(name, func(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
			var a arguments
			if err := json.Unmarshal(raw, &a); err != nil {
				return live.Fail(err)
			}
			e, err := build(ctx, d, a)
			if err != nil {
				return err
			}
			return send(ctx, d, class, e)
		})
	}
}
