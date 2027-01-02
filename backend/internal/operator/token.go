package operator

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apitokens"
	"app/internal/apiwrite"
	"app/models"
)

var tokenAbilities = []string{"read", "read:sensitive", "write", "write:sensitive", "deploy", "delete", "root"}

func init() {
	add(Command{Name: "api:token", Input: `{name=cli : The description of the token} {--abilities=root : Abilities with commas between them: read, read:sensitive, write, write:sensitive, deploy, delete or root}
 {--days= : The number of days until the token expires, or nothing for no limit}`,
		Help: "Create an API token of the root user for the root team, and enable the API", Run: createToken})
}

// createToken is the way into an installation without web pages.
func createToken(c *Console) error {
	abilities := []any{}
	for ability := range strings.SplitSeq(c.Text("abilities"), ",") {
		if ability = strings.TrimSpace(ability); !slices.Contains(tokenAbilities, ability) {
			return c.Fail("%q is not an ability. Use: %s.", ability, strings.Join(tokenAbilities, ", "))
		}
		abilities = append(abilities, ability)
	}
	var expires any
	if c.Has("days") {
		days, err := strconv.Atoi(c.Text("days"))
		if err != nil || days < 1 || days > 3650 {
			return c.Fail("--days must be a number from 1 to 3650.")
		}
		expires = c.Now().AddDate(0, 0, days)
	}
	name := strings.TrimSpace(c.Text("name"))
	if name == "" || len(name) > 255 {
		return c.Fail("The name must have 1 to 255 characters.")
	}
	var root bool
	if err := c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM team_user WHERE user_id=0 AND team_id=0)`).Scan(&root); err != nil {
		return err
	}
	if !root {
		return c.Fail("There is no root user. Set ROOT_USERNAME, ROOT_USER_EMAIL and ROOT_USER_PASSWORD in .env and restart Coolify, or register in the browser.")
	}
	secret, plain, enabled := apitokens.NewSecret(), "", false
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		settings, err := models.Lock[models.InstanceSettings](u.Ctx, 0)
		if err != nil {
			return err
		}
		if settings == nil {
			return c.Fail("The instance has no settings yet. Wait for the end of the start.")
		}
		if enabled = !settings.IsAPIEnabled; enabled {
			if err := models.Update(u.Ctx, settings, apiwrite.M("is_api_enabled", true)); err != nil {
				return err
			}
			if err := u.Audit("cli.api.instance.enabled", apiwrite.M("team_id", 0)); err != nil {
				return err
			}
		}
		token, err := models.Create[models.PersonalAccessToken](u.Ctx, apiwrite.M("tokenable_type", apiwrite.ModelOf("user").Class, "tokenable_id", 0, "name", name,
			"token", apitokens.Hash(secret), "abilities", abilities, "expires_at", expires, "team_id", "0"))
		if err != nil {
			return err
		}
		plain = strconv.FormatInt(token.ID, 10) + "|" + secret
		return u.Audit("cli.api_token.created", apiwrite.M("team_id", 0, "api_token_name", name, "abilities", abilities, "expires_at", expiry(expires)))
	}); err != nil {
		return err
	}
	if enabled {
		c.Line("The API was disabled. It is enabled now.")
	}
	c.Line("Copy the token now, because Coolify cannot show it again:\n%s", plain)
	return nil
}

func expiry(at any) any {
	if at, ok := at.(time.Time); ok {
		return at.Format(time.RFC3339)
	}
	return nil
}
