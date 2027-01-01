// Package admin serves the page of the root user of Coolify Cloud, which signs in as another user.
package admin

import (
	"database/sql"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
)

// RootOnly serves the instance admin page. It exists only on Coolify Cloud and in development, and only for the root user,
// also while the root user works as another user.
func RootOnly(handler webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		if !c.Cloud() && c.App.Env != "local" || !c.RootUser() {
			return nil, webaction.Refused
		}
		return handler(c)
	}
}

func Index(c *webauth.Context) (*webauth.Response, error) {
	var active, inactive int
	err := c.App.DB.QueryRowContext(c, `SELECT COUNT(DISTINCT s.team_id) FILTER (WHERE s.stripe_invoice_paid),COUNT(DISTINCT s.team_id) FILTER (WHERE NOT s.stripe_invoice_paid)
 FROM subscriptions s JOIN teams t ON t.id=s.team_id`).Scan(&active, &inactive)
	if err != nil {
		return nil, err
	}
	return c.Render("Admin/Index", inertia.P("title", "Admin | Coolify", "currentUser", inertia.P("name", c.User.Name, "email", c.User.Email),
		"activeSubscribers", active, "inactiveSubscribers", inactive, "impersonating", c.Impersonating()))
}

func Search(c *webauth.Context) (*webauth.Response, error) {
	users := []inertia.Props{}
	search, _ := c.Form().Get("search").(string)
	if search == "" {
		return c.JSON(http.StatusOK, inertia.P("users", users))
	}
	err := webshell.Rows(c, `SELECT id,name,email,EXISTS(SELECT 1 FROM team_user m JOIN subscriptions s ON s.team_id=m.team_id AND s.stripe_invoice_paid WHERE m.user_id=users.id)
 FROM users WHERE name LIKE '%'||$1||'%' OR email LIKE '%'||$1||'%' ORDER BY id`, func(rows *sql.Rows) error {
		var id int64
		var name, email string
		var pays bool
		err := rows.Scan(&id, &name, &email, &pays)
		users = append(users, inertia.P("id", id, "name", name, "email", email, "hasActiveSubscription", pays))
		return err
	}, search)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("users", users))
}

func SwitchUser(c *webauth.Context) (*webauth.Response, error) {
	if c.User.ID != 0 {
		return nil, webaction.Refused
	}
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("userId", "required|integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := c.Impersonate(apiwrite.Int(form.Get("userId"))); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("dashboard")))
}

func Back(c *webauth.Context) (*webauth.Response, error) {
	switched, err := c.StopImpersonation()
	if err != nil {
		return nil, err
	}
	if switched {
		return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("admin.index")))
	}
	return c.JSON(http.StatusOK, []any{})
}
