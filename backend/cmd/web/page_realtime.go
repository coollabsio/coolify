package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("GET broadcasting/auth", authorizeChannel)
	})
}

var (
	// The realtime server gives each connection an ID of this form. The same secret signs the HTTP API of that server, so
	// no other text may get a signature.
	socketID        = regexp.MustCompile(`\A\d+\.\d+\z`)
	numberedChannel = regexp.MustCompile(`\Aprivate-(team|user)\.(\d+)\z`)
	deploymentLog   = regexp.MustCompile(`\Aprivate-deployment\.([^.]+)\z`)
)

// authorizeChannel signs the subscription of a page to a private channel. The rules are those of routes/channels.php.
func authorizeChannel(c *webauth.Context) (*webauth.Response, error) {
	c.Session.Reflash()
	channel, socket := c.Input.String("channel_name"), c.Input.String("socket_id")
	denied := &webauth.Abort{Status: http.StatusForbidden}
	if c.User == nil || !socketID.MatchString(socket) {
		return nil, denied
	}
	allowed, err := listens(c, channel)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, denied
	}
	mac := hmac.New(sha256.New, []byte(webauth.Setting("PUSHER_APP_SECRET", "coolify")))
	mac.Write([]byte(socket + ":" + channel))
	return c.JSON(http.StatusOK, inertia.P("auth", webauth.Setting("PUSHER_APP_KEY", "coolify")+":"+hex.EncodeToString(mac.Sum(nil))))
}

func listens(c *webauth.Context, channel string) (bool, error) {
	if found := numberedChannel.FindStringSubmatch(channel); found != nil {
		id, err := strconv.ParseInt(found[2], 10, 64)
		if err != nil {
			return false, nil
		}
		if found[1] == "user" {
			return id == c.User.ID, nil
		}
		return opensTeam(c, id), nil
	}
	found := deploymentLog.FindStringSubmatch(channel)
	if found == nil {
		return false, nil
	}
	allowed := false
	err := c.Write(func(u *apiwrite.Unit) error {
		deployment, err := webplace.First(u, "application_deployment_queue", "id", "deployment_uuid=$1", found[1])
		if err != nil || deployment == nil {
			return err
		}
		p, err := webresource.OpenModel(c, u, `App\Models\Application`, apiwrite.Int(deployment.Raw("application_id")))
		if _, refused := errors.AsType[*webauth.Abort](err); refused {
			return nil
		}
		if err != nil {
			return err
		}
		allowed = opensTeam(c, p.Place.Team)
		return nil
	})
	return allowed, err
}

// opensTeam tells whether the user is a member of the team and has the two-factor authentication that the team requires.
func opensTeam(c *webauth.Context, id int64) bool {
	team := c.User.TeamByID(id)
	return team != nil && (!team.TwoFactorRequired || c.User.TwoFactor)
}
