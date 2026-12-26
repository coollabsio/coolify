package webauth

import (
	"database/sql"
	"errors"
	"strings"

	"app/internal/apiwrite"
)

// Cloud reads whether this instance is Coolify Cloud. The start command computes COOLIFY_CLOUD from SELF_HOSTED.
func Cloud() bool { return flag("COOLIFY_CLOUD", false) }

// Cloud tells whether this instance is Coolify Cloud.
func (c *Context) Cloud() bool { return c.App.Write != nil && c.App.Write.Cloud }

// Plan is the subscription of a team on Coolify Cloud. Every team of a self-hosted instance has the empty plan.
type Plan struct {
	// ID is the subscription, or 0. The root team pays nothing and can have none.
	ID int64
	// Active is isSubscriptionActive(). Ending is isSubscriptionOnGracePeriod(): the team cancelled, and the paid period goes on.
	Active, Ending, PastDue bool
}

// Plan reads the subscription of the session team once for each request.
func (c *Context) Plan() (Plan, error) {
	if !c.Cloud() || c.Team == nil {
		return Plan{}, nil
	}
	if c.plan == nil || c.planOf != c.Team.ID {
		var plan Plan
		err := c.App.DB.QueryRowContext(c, `SELECT id,COALESCE(stripe_invoice_paid,false),COALESCE(stripe_cancel_at_period_end,false),COALESCE(stripe_past_due,false)
 FROM subscriptions WHERE team_id=$1 ORDER BY id LIMIT 1`, c.Team.ID).Scan(&plan.ID, &plan.Active, &plan.Ending, &plan.PastDue)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Plan{}, err
		}
		if Setting("SUBSCRIPTION_PROVIDER", "") != "stripe" {
			plan.Active, plan.Ending = false, false
		}
		plan.Active = plan.Active || c.Team.ID == 0
		c.plan, c.planOf = &plan, c.Team.ID
	}
	return *c.plan, nil
}

// decideOnCloud sends the user to the page that proves the email address, or to the plans. done stops the other checks of
// DecideWhatToDoWithUser.
func (c *Context) decideOnCloud() (response *Response, done bool, err error) {
	table := c.App.Table
	if c.User.InstanceAdmin() && (strings.HasPrefix(c.Route.Name, "settings.") || c.path == "admin") {
		return nil, true, nil
	}
	if !c.User.Verified {
		if c.PathIs(table.UnverifiedPaths...) || c.Route.Name == "verify.verify" {
			return nil, true, nil
		}
		return c.Redirect(c.Path("verify.email")), true, nil
	}
	plan, err := c.Plan()
	if err != nil || plan.Active || plan.Ending || c.PathIs(table.UnsubscribedPaths...) {
		return nil, false, err
	}
	if strings.HasPrefix(c.path, "invitations") {
		return nil, true, nil
	}
	return c.Redirect(c.Path("subscription.index")), true, nil
}

const (
	impersonatorKey  = "impersonator_id"
	impersonatingKey = "impersonating"
)

// Impersonating tells whether the root user works as another user.
func (c *Context) Impersonating() bool { return c.Session.Get(impersonatingKey).Truthy() }

// RootUser tells whether the root user sends the request, also as another user.
func (c *Context) RootUser() bool {
	id, ok := c.Session.Int(impersonatorKey)
	return c.User != nil && (c.User.ID == 0 || ok && id == 0)
}

// Impersonate is App\Actions\Admin\ImpersonateUser. The session keeps the root user, who can go back.
func (c *Context) Impersonate(id int64) error {
	user, err := loadUser(c, c.App.DB, "id=$1", id)
	if err != nil {
		return err
	}
	if user == nil {
		return Missing("User")
	}
	root := c.User.ID
	c.Session.Put(impersonatorKey, root)
	c.Session.Put(impersonatingKey, true)
	var from, to any
	if c.Team != nil {
		from = c.Team.ID
	}
	team := user.firstTeam()
	if team != nil {
		to = team.ID
	}
	c.Audit("ui.user.impersonated", "info", apiwrite.M("team_id", from, "resource", "user", "user_name", user.Name, "target_user_id", user.ID, "target_team_id", to))
	return c.become(user, team)
}

// StopImpersonation is App\Actions\Admin\StopImpersonation. It is false when no root user is behind the session.
func (c *Context) StopImpersonation() (bool, error) {
	if id, ok := c.Session.Int(impersonatorKey); !ok || id != 0 {
		return false, nil
	}
	user, err := loadUser(c, c.App.DB, "id=$1", 0)
	if err != nil || user == nil {
		return false, err
	}
	c.Session.Forget(impersonatorKey, impersonatingKey)
	return true, c.become(user, user.firstTeam())
}

func (u *User) firstTeam() *Team {
	if team := u.resolveStoredTeam(); team != nil {
		return team
	}
	if len(u.TeamsTemp) > 0 {
		return u.TeamsTemp[0]
	}
	return nil
}

// become signs the user in and opens the team. Without a team, the next request selects one.
func (c *Context) become(user *User, team *Team) error {
	if err := c.login(user, false); err != nil {
		return err
	}
	if team == nil {
		c.Session.Forget("currentTeam")
		c.Team = nil
		return nil
	}
	return c.openTeam(team)
}
