package webaccount

import (
	"database/sql"
	"net/http"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/pictures"
	"app/internal/webauth"
)

func registerTeam(app *webauth.App) {
	app.Handle("team.index", func(c *webauth.Context) (*webauth.Response, error) { return teamPage(c, c.Team, nil, nil) })
	app.Handle("team.update", updateTeam)
	app.HandleUpload("team.avatar.store", pictureLimit, storeTeamPicture)
	app.Handle("team.avatar.destroy", deleteTeamPicture)
	app.Handle("team.avatar", teamPicture)
	app.Handle("team.member.avatar", memberPicture)
	app.Handle("team.member.index", membersPage)
	app.Handle("team.member.role", changeRole)
	app.Handle("team.member.remove", removeMember)
	app.Handle("team.member.access", saveAccess)
	app.Handle("team.member.invitation-access", checkAccess)
	app.Handle("team.member.invite", invite)
	app.Handle("team.member.invitation.revoke", revokeInvitation)
	app.Handle("team.audit-log", auditLog)
	app.Handle("team.admin-view", adminView)
	app.Handle("team.admin-view.delete", deleteInstanceUser)
	app.Handle("team.danger-zone", dangerZone)
	app.Handle("team.danger-zone.refresh", refreshDangerZone)
	app.Handle("team.danger-zone.delete", deleteTeam)
}

func navigates(c *webauth.Context) (on bool, err error) {
	err = c.App.DB.QueryRowContext(c, `SELECT COALESCE(is_wire_navigate_enabled,true) FROM instance_settings WHERE id=0`).Scan(&on)
	return on, err
}

// teamLayout is App\Support\TeamLayout::props().
func teamLayout(c *webauth.Context, team *webauth.Team) (inertia.Props, error) {
	on, err := navigates(c)
	if err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	add := func(shown bool, label, route string) {
		if shown {
			items = append(items, inertia.P("label", label, "breadcrumb", "Team", "search_text", label+" Team", "href", c.RouteURL(route), "navigate", on))
		}
	}
	add(true, "General", "team.index")
	add(true, "Members", "team.member.index")
	add(team.Admin(), "Audit log", "team.audit-log")
	add(true, "Image Scanning", "team.image-scanning")
	add(c.User.InstanceAdmin(), "Admin View", "team.admin-view")
	add(team.Role == "owner", "Danger Zone", "team.danger-zone")
	return inertia.P("searchItems", items), nil
}

// formTeam is the team that the page showed when the user sent the form: a team of the user, else 404.
func formTeam(c *webauth.Context) (*webauth.Team, error) {
	id, ok := numeric(c.Form().Get("teamId"))
	if !ok {
		return nil, webauth.Fail("teamId", "The team is missing.")
	}
	if team := c.User.TeamByID(id); team != nil {
		return team, nil
	}
	return nil, webauth.Missing("Team")
}

var teamToggles = []string{"is_mcp_server_enabled", "is_build_server_fallback_enabled", "is_two_factor_required", "is_terminal_api_enabled"}

func teamPage(c *webauth.Context, team *webauth.Team, failed, values inertia.Props) (*webauth.Response, error) {
	var name string
	var description *string
	var picture webauth.Image
	var updated sql.NullTime
	var mcp, fallback, twoFactor, terminal bool
	err := c.App.DB.QueryRowContext(c, `SELECT name,description,COALESCE(avatar_path,''),COALESCE(avatar_storage_type,''),avatar_s3_storage_id,updated_at,
 COALESCE(is_mcp_server_enabled,true),COALESCE(is_build_server_fallback_enabled,true),COALESCE(is_two_factor_required,false),COALESCE(is_terminal_api_enabled,false)
 FROM teams WHERE id=$1`, team.ID).Scan(&name, &description, &picture.Path, &picture.Storage, &picture.StorageID, &updated, &mcp, &fallback, &twoFactor, &terminal)
	if err != nil {
		return nil, err
	}
	picture.Version = updated.Time.Unix()
	avatar, err := c.ImageURL(picture, "team.avatar", "team_id", strconv.FormatInt(team.ID, 10))
	if err != nil {
		return nil, err
	}
	layout, err := teamLayout(c, team)
	if err != nil {
		return nil, err
	}
	var kept any
	if len(values) > 0 {
		kept = values
	}
	props := inertia.P("title", "Teams | Coolify", "team", inertia.P("id", team.ID, "name", name, "description", description, "avatarUrl", avatar, "initial", initial(name, ""),
		"is_mcp_server_enabled", mcp, "is_build_server_fallback_enabled", fallback, "is_two_factor_required", twoFactor, "is_terminal_api_enabled", terminal),
		"values", kept, "canUpdate", team.Admin(), "teamLayout", layout)
	if len(failed) > 0 {
		props = props.With("errors", failed)
	}
	return c.Render("Team/Index", props)
}

// answerTeam is the page again, at the URL of the page that sent the form, with a toast.
func answerTeam(c *webauth.Context, team *webauth.Team, kind, text string, failed, values inertia.Props) (*webauth.Response, error) {
	if kind != "" {
		flash(c, toast(kind, text))
	}
	c.RenderAs(c.Path("team.index"))
	return teamPage(c, team, failed, values)
}

func answerTeamError(c *webauth.Context, team *webauth.Team, err error, values inertia.Props) (*webauth.Response, error) {
	if r, ok := notPorted(err); ok {
		return r, nil
	}
	text, ok := errorText(c, err)
	if !ok {
		return nil, err
	}
	return answerTeam(c, team, "error", text, nil, values)
}

const twoFactorFirst = refusal("Enable two-factor authentication on your profile before you require it for the team.")

func updateTeam(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	form, values := apiwrite.Input{Map: apiwrite.M()}, inertia.Props{}
	sent := c.Form()
	for _, field := range append([]string{"name", "description"}, teamToggles...) {
		form.Set(field, sent.Get(field))
		values = append(values, inertia.Prop{Name: field, Value: c.Input[field]})
	}
	messages := apiwrite.MessagesOf("combinedMessages()")
	messages["name.required"] = "The Name field is required."
	rules := []apiwrite.FieldRules{{Name: "name", Rules: apiwrite.RulesOf("nameRules()")}, {Name: "description", Rules: apiwrite.RulesOf("descriptionRules()")}}
	for _, field := range teamToggles {
		rules = append(rules, apiwrite.F(field, "boolean"))
	}
	if errs := form.Validate(messages, rules...); errs.Any() {
		return answerTeam(c, team, "", "", firstMessages(errs), values)
	}
	if !team.Admin() {
		return answerTeamError(c, team, webauth.Forbidden, values)
	}
	loaded, _ := sent.Get("loadedToggles").(*apiwrite.Map)
	err = c.Write(func(u *apiwrite.Unit) error {
		record, err := u.Load("team", "id=$1", team.ID)
		if err != nil {
			return err
		}
		if record == nil {
			return webauth.Missing("Team")
		}
		requires := loaded != nil && loaded.Has("is_two_factor_required") && truthy(loaded.Get("is_two_factor_required"))
		if apiwrite.Bool(form.Get("is_two_factor_required")) && !requires && !apiwrite.Bool(record.Get("is_two_factor_required")) && !c.User.TwoFactor {
			return twoFactorFirst
		}
		changes := apiwrite.M("name", form.Text("name"), "description", form.Get("description"))
		for _, field := range teamToggles {
			on := apiwrite.Bool(form.Get(field))
			if loaded == nil || !loaded.Has(field) || truthy(loaded.Get(field)) != on {
				changes.Set(field, on)
			}
		}
		before := apiwrite.Bool(record.Get("is_terminal_api_enabled"))
		if err := record.Fill(changes); err != nil {
			return err
		}
		if err := u.Save(record); err != nil {
			return err
		}
		if after := apiwrite.Bool(record.Get("is_terminal_api_enabled")); after != before {
			return u.Audit("ui.team.terminal_api_updated", apiwrite.M("team_id", team.ID, "is_terminal_api_enabled", after), "warning")
		}
		return nil
	})
	if err != nil {
		if err == error(twoFactorFirst) {
			values = values.With("is_two_factor_required", false)
		}
		return answerTeamError(c, team, err, values)
	}
	if err := c.RefreshTeam(); err != nil {
		return nil, err
	}
	return answerTeam(c, team, "success", "Team updated.", nil, nil)
}

const pictureLimit = 32 << 20

func upload(c *webauth.Context, field string) *apiwrite.File {
	file, ok := c.Files[field]
	if !ok {
		return nil
	}
	return &apiwrite.File{Path: file.Path, Size: file.Size, Name: file.Name}
}

func storeTeamPicture(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	if !team.Admin() {
		return answerTeamError(c, team, webauth.Forbidden, nil)
	}
	contents, errs, err := pictures.Check("avatar", upload(c, "avatar"))
	if err == nil && errs.Any() {
		err = webauth.Errors(errs)
	}
	if err == nil {
		err = c.Write(func(u *apiwrite.Unit) error {
			record, err := u.Load("team", "id=$1", team.ID)
			if err != nil {
				return err
			}
			return pictures.Store(u, record, "avatar", "team-avatars/"+strconv.FormatInt(team.ID, 10)+"/avatar.jpg", "team avatar", contents)
		})
	}
	if err != nil {
		return answerTeamError(c, team, err, nil)
	}
	if err := c.RefreshTeam(); err != nil {
		return nil, err
	}
	return answerTeam(c, team, "success", "Team avatar updated.", nil, nil)
}

func deleteTeamPicture(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	if !team.Admin() {
		return answerTeamError(c, team, webauth.Forbidden, nil)
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		record, err := u.Load("team", "id=$1", team.ID)
		if err != nil {
			return err
		}
		return pictures.Delete(u, record, "avatar", true)
	})
	if err != nil {
		return answerTeamError(c, team, err, nil)
	}
	if err := c.RefreshTeam(); err != nil {
		return nil, err
	}
	return answerTeam(c, team, "success", "Team avatar removed.", nil, nil)
}

// picture answers the avatar or icon of a record that the user may see.
func picture(c *webauth.Context, kind, field string, id int64) (*webauth.Response, error) {
	var contents []byte
	err := c.Write(func(u *apiwrite.Unit) error {
		list, err := u.List(kind, "id", "id=$1", id)
		if err == nil && len(list) > 0 {
			contents, err = pictures.Contents(u, list[0], field)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if contents == nil {
		return nil, webauth.NotFound
	}
	return &webauth.Response{Status: http.StatusOK, Body: contents, Header: http.Header{
		"Content-Type": {"image/jpeg"}, "Cache-Control": {"immutable, max-age=31536000, private"}}}, nil
}

func teamPicture(c *webauth.Context) (*webauth.Response, error) {
	id, err := strconv.ParseInt(c.Params["team_id"], 10, 64)
	if err != nil || c.User.TeamByID(id) == nil {
		return nil, webauth.Missing("Team")
	}
	return picture(c, "team", "avatar", id)
}

// memberPicture is the avatar of a user in one of the teams of the user.
func memberPicture(c *webauth.Context) (*webauth.Response, error) {
	id, err := strconv.ParseInt(c.Params["user_id"], 10, 64)
	if err != nil {
		return nil, webauth.Missing("User")
	}
	shared := id == c.User.ID
	if !shared {
		if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM team_user a JOIN team_user b ON b.team_id=a.team_id WHERE a.user_id=$1 AND b.user_id=$2)`,
			id, c.User.ID).Scan(&shared); err != nil {
			return nil, err
		}
	}
	if !shared {
		return nil, webauth.Missing("User")
	}
	return picture(c, "user", "avatar", id)
}
