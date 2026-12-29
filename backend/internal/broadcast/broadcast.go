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
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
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
	pusher := config.Get().Pusher
	path := "/apps/" + pusher.ID + "/events"
	query := url.Values{
		"auth_key": {pusher.Key}, "auth_timestamp": {fmt.Sprint(time.Now().Unix())}, "auth_version": {"1.0"},
		"body_md5": {hex.EncodeToString(digest[:])},
	}
	// Reverb signs the values without URL escapes. They come from the configuration of the instance.
	signed, _ := url.QueryUnescape(query.Encode())
	mac := hmac.New(sha256.New, []byte(pusher.Secret))
	mac.Write([]byte("POST\n" + path + "\n" + signed))
	query.Set("auth_signature", hex.EncodeToString(mac.Sum(nil)))

	response, err := d.HTTP.Do(ctx, outbound.Request{
		Method: http.MethodPost, URL: pusher.BackendScheme + "://" + pusher.BackendHost + ":" + pusher.BackendPort + path, Query: query, Body: body, Redirects: outbound.NoRedirects,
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
