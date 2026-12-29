// Package realtime signs the subscriptions of the pages to private channels.
package realtime

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"

	"app/internal/config"
	"app/internal/inertia"
	"app/internal/realtime"
	"app/internal/webauth"
)

// The realtime server gives each connection an ID of this form. The same secret signs the HTTP API of that server, so
// no other text may get a signature.
var socketID = regexp.MustCompile(`\A\d+\.\d+\z`)

// Authorize signs the subscription of a page to a private channel. The rules are those of routes/channels.php.
func Authorize(c *webauth.Context) (*webauth.Response, error) {
	c.Session.Reflash()
	channel, socket := c.Input.String("channel_name"), c.Input.String("socket_id")
	denied := &webauth.Abort{Status: http.StatusForbidden}
	if c.User == nil || !socketID.MatchString(socket) {
		return nil, denied
	}
	allowed, err := realtime.Allowed(c, c.App.DB, c.User.ID, channel)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, denied
	}
	mac := hmac.New(sha256.New, []byte(config.Get().Pusher.Secret))
	data := `{"user_id":"` + strconv.FormatInt(c.User.ID, 10) + `"}`
	mac.Write([]byte(socket + ":" + channel + ":" + data))
	return c.JSON(http.StatusOK, inertia.P("auth", config.Get().Pusher.Key+":"+hex.EncodeToString(mac.Sum(nil)), "channel_data", data))
}
