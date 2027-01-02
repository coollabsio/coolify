package teams

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/sqltext"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// AdminView lists the users of the instance.
func AdminView(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return c.Redirect(c.Path("dashboard")), nil
	}
	search := text(c, "search", "")
	filter := oneOf(c, "teamFilter", "all", "current", "outside")
	sort := oneOf(c, "sort", "name_asc", "name_desc", "email_asc", "email_desc")
	list := newPages(c, 1, 10)
	const chosen = ` FROM users WHERE id<>$1 AND ($2='' OR name LIKE '%'||$2||'%' OR email LIKE '%'||$2||'%')
 AND ($3='all' OR EXISTS(SELECT 1 FROM team_user m WHERE m.user_id=users.id AND m.team_id=$4)=($3='current'))`
	args := []any{c.User.ID, strings.TrimSpace(search), filter, c.Team.ID}
	if err := c.App.DB.QueryRowContext(c, `SELECT COUNT(*)`+chosen, args...).Scan(&list.total); err != nil {
		return nil, err
	}
	users := []inertia.Props{}
	field, direction, _ := strings.Cut(sort, "_")
	err := webshell.Rows(c, `SELECT id,name,email`+chosen+` ORDER BY `+sqltext.Name(field)+` `+sqltext.Name(direction)+`,id LIMIT $5 OFFSET $6`, func(rows *sql.Rows) error {
		var id int64
		var name, email string
		err := rows.Scan(&id, &name, &email)
		users = append(users, inertia.P("id", id, "name", name, "email", email, "initial", webaction.Initial(name, email)))
		return err
	}, append(args, list.size, (list.current-1)*list.size)...)
	if err != nil {
		return nil, err
	}
	layout, err := teamLayout(c, c.Team)
	if err != nil {
		return nil, err
	}
	return c.Render("Team/AdminView", inertia.P("title", "Team Admin | Coolify", "teamLayout", layout,
		"filters", inertia.P("search", search, "teamFilter", filter, "sort", sort, "perPage", list.size), "users", list.props(users)))
}

// rootRank is the rank of a user in the root team, or 0. It is read again in the transaction.
func rootRank(u *apiwrite.Unit, user int64) (int, error) {
	var role string
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE(role,'') FROM team_user WHERE team_id=0 AND user_id=$1`, user).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return ranks[role], err
}

func DeleteInstanceUser(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webaction.Refused
	}
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("id", "required|integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := c.EnsurePassword(c.Input.String("password")); err != nil {
		return nil, err
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		user, err := models.Load[models.User](u.Ctx, "id=$1", apiwrite.Int(form.Get("id")))
		if err != nil {
			return err
		}
		switch {
		case user == nil:
			return webauth.Refusal("User not found")
		case user.ID == 0:
			return webauth.Refusal("The root user cannot be deleted.")
		case user.ID == c.User.ID:
			return webauth.Refusal("Delete your own account from your profile.")
		}
		own, err := rootRank(u, c.User.ID)
		if err != nil {
			return err
		}
		other, err := rootRank(u, user.ID)
		if err != nil {
			return err
		}
		if own == 0 || other > own {
			return webauth.Refusal("You cannot delete a user with a higher role in the root team.")
		}
		if err := models.Delete(u.Ctx, user); err != nil {
			return err
		}
		return u.Audit("ui.user.deleted", apiwrite.M("team_id", c.Team.ID, "resource", "user", "deleted_user_id", user.ID))
	})
	if err != nil {
		return webaction.AnswerError(c, err)
	}
	return c.JSON(http.StatusOK, []any{})
}
