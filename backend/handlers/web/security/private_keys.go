package security

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/privatekeys"
	"app/internal/sshkeys"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// keyUses are the tables that use a private key.
type keyUses struct{ servers, storages, applications, github, gitlab, gitea, nodes, workloads, stacks bool }

func (k keyUses) any() bool {
	return k.servers || k.storages || k.applications || k.github || k.gitlab || k.gitea || k.nodes || k.workloads || k.stacks
}

// onlyGithub is isOnlyGithubAppKey(): GitHub makes App keys as RSA 2048 and has no other type.
func (k keyUses) onlyGithub() bool { return k == keyUses{github: true} }

func usesOf(u *apiwrite.Unit, key int64) (k keyUses, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT EXISTS(SELECT 1 FROM servers WHERE private_key_id=$1 AND deleted_at IS NULL),
 EXISTS(SELECT 1 FROM s3_storages WHERE private_key_id=$1), EXISTS(SELECT 1 FROM applications WHERE private_key_id=$1 AND deleted_at IS NULL),
 EXISTS(SELECT 1 FROM github_apps WHERE private_key_id=$1), EXISTS(SELECT 1 FROM gitlab_apps WHERE private_key_id=$1),
 EXISTS(SELECT 1 FROM gitea_apps WHERE private_key_id=$1), EXISTS(SELECT 1 FROM nodes WHERE private_key_id=$1),
 EXISTS(SELECT 1 FROM node_workloads WHERE private_key_id=$1), EXISTS(SELECT 1 FROM node_stacks WHERE private_key_id=$1)`, key).
		Scan(&k.servers, &k.storages, &k.applications, &k.github, &k.gitlab, &k.gitea, &k.nodes, &k.workloads, &k.stacks)
	return k, err
}

func PrivateKeys(c *webauth.Context) (*webauth.Response, error) { return keyList(c, nil) }

func keyList(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	list := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		// PHP reads the rows without an order.
		keys, err := models.ListOwned[models.PrivateKey](u.Ctx, c.Team.ID, "ctid", "true")
		if err != nil {
			return err
		}
		for _, key := range keys {
			uses, err := usesOf(u, key.ID)
			if err != nil {
				return err
			}
			weak := sshkeys.StrengthOf(key.PrivateKey.Text(u.Crypt)).Weak
			list = append(list, inertia.P("uuid", key.UUID, "name", key.Name, "description", key.Description, "canView", canViewKeys(c),
				"isWeak", weak, "isOnlyGithubAppKey", weak && uses.onlyGithub(), "isInUse", uses.any(), "editorUrl", c.Path("security.private-key.editor", "key_uuid", key.UUID)))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var create any
	if c.Team.Admin() {
		create = privatekeys.FormProps(c)
	}
	return render(c, "Security/PrivateKeys", "Keys & Tokens", inertia.P("privateKeys", list, "create", create), errs)
}

// canViewKeys is the view policy: the keys of the root team are for its admins.
func canViewKeys(c *webauth.Context) bool { return c.Team.ID != 0 || c.Team.Admin() }

func GeneratePrivateKey(c *webauth.Context) (*webauth.Response, error) {
	c.RenderAs(c.Path("security.private-key.index"))
	err := error(webauth.Forbidden)
	if c.Team.Admin() {
		_, err = privatekeys.Generate(c, text(c.Form().Get("type")), c.Team.ID)
	}
	if err != nil {
		if err := flashKeyError(c, err); err != nil {
			return nil, err
		}
		return keyList(c, nil)
	}
	webshell.FlashToast(c, webshell.Toast("success", "Private key generated successfully."))
	return keyList(c, nil)
}

// keyMessage is message() with the refusals of privatekeys.
func keyMessage(err error) (string, bool) {
	var refused privatekeys.Refusal
	if errors.As(err, &refused) {
		return string(refused), true
	}
	return message(err)
}

func flashKeyError(c *webauth.Context, err error) error {
	text, ok := keyMessage(err)
	if !ok {
		return err
	}
	webshell.FlashToast(c, webshell.Toast("error", text))
	return nil
}

func CleanupPrivateKeys(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		keys, err := models.ListOwned[models.PrivateKey](u.Ctx, c.Team.ID, "id", "true")
		if err != nil {
			return err
		}
		for _, key := range keys {
			uses, err := usesOf(u, key.ID)
			if err != nil {
				return err
			}
			if uses.any() {
				continue
			}
			if err := models.Delete(u.Ctx, key); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("toast", webshell.HtmlToast("success", "Unused keys have been cleaned up.")))
}

func InspectPrivateKey(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	return c.JSON(200, privatekeys.Inspect(c.Form().Get("value")))
}

// StorePrivateKey answers with the page, or with JSON for the dialog of the global search.
func StorePrivateKey(c *webauth.Context) (*webauth.Response, error) {
	c.RenderAs(c.Path("security.private-key.index"))
	in := privatekeys.Input(c)
	if errs := privatekeys.Check(in); errs.Any() {
		if c.WantsJSON() {
			return c.JSON(422, inertia.P("errors", webaction.FirstMessages(errs)))
		}
		return keyList(c, errs)
	}
	err := error(webauth.Forbidden)
	if c.Team.Admin() {
		if err = sameTeam(c); err == nil {
			_, err = privatekeys.Create(c, in, c.Team.ID)
		}
	}
	switch {
	case err != nil && c.WantsJSON():
		text, ok := keyMessage(err)
		if !ok {
			return nil, err
		}
		return c.JSON(400, inertia.P("toast", webshell.Toast("error", text)))
	case err != nil:
		if err := flashKeyError(c, err); err != nil {
			return nil, err
		}
		return keyList(c, nil)
	case c.WantsJSON():
		return c.JSON(200, inertia.P("redirect", c.Path("security.private-key.index")))
	}
	c.Flash("privateKeyCreated", true)
	webshell.FlashToast(c, webshell.Toast("success", "Private key created successfully."))
	return keyList(c, nil)
}

// withKey opens a key of the session team.
func withKey(c *webauth.Context, fn func(u *apiwrite.Unit, key *models.PrivateKey) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		key, err := models.LoadOwned[models.PrivateKey](u.Ctx, c.Team.ID, "uuid=$2", c.Params["key_uuid"])
		if err != nil {
			return err
		}
		if key == nil {
			return webauth.NotFound
		}
		if !canViewKeys(c) {
			return &webauth.Abort{Status: 403, Message: "You do not have permission to view this private key."}
		}
		return fn(u, key)
	})
}

// changeKey is withKey for a user who can update and delete the keys of the team.
func changeKey(c *webauth.Context, fn func(u *apiwrite.Unit, key *models.PrivateKey) error) error {
	return withKey(c, func(u *apiwrite.Unit, key *models.PrivateKey) error {
		if !c.Team.Admin() {
			return webauth.Forbidden
		}
		return fn(u, key)
	})
}

func EditPrivateKey(c *webauth.Context) (*webauth.Response, error) {
	var props inertia.Props
	var opened *models.PrivateKey
	err := withKey(c, func(u *apiwrite.Unit, key *models.PrivateKey) error {
		opened = key
		uses, err := usesOf(u, key.ID)
		if err != nil {
			return err
		}
		usages, err := usedBy(c, u.Tx, key.ID, c.Query("search"))
		if err != nil {
			return err
		}
		private := key.PrivateKey.Text(u.Crypt)
		strength := sshkeys.StrengthOf(private)
		var weak any
		if strength.Weak {
			weak = inertia.P("type", strings.ToUpper(strength.Kind), "bits", strength.Bits, "minStrongRsaBits", sshkeys.MinStrongBits, "isOnlyGithubAppKey", uses.onlyGithub())
		}
		props = inertia.P("uuid", key.UUID, "name", key.Name, "description", key.Description, "publicKey", sshkeys.PublicKey(private),
			"fingerprint", key.Fingerprint, "isGitRelated", key.IsGitRelated, "isInUse", uses.any(), "weak", weak, "usages", usages)
		return nil
	})
	if err != nil {
		return nil, err
	}
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	required, err := c.RequiresPassword()
	if err != nil {
		return nil, err
	}
	var rotation any
	if c.Team.Admin() {
		if rotation, err = privatekeys.Rotation(c, opened); err != nil {
			return nil, err
		}
	}
	url := func(action string) string { return c.Path("security.private-key."+action, "key_uuid", opened.UUID) }
	return c.JSON(200, append(props, inertia.P("canUpdate", c.Team.Admin(), "canDelete", c.Team.Admin(),
		"skipPassword", !required || c.RecentlyConfirmed() || settings.DisableTwoStepConfirmation, "rotation", rotation,
		"urls", inertia.P("update", url("update"), "delete", url("destroy"), "reveal", url("reveal"), "rotate", url("rotate")))...))
}

// usedByLimit is ListPrivateKeyUsages::LIMIT.
const usedByLimit = 20

var escapeLike = strings.NewReplacer("%", `\%`, "_", `\_`, `\`, `\\`)

// usedBy is ListPrivateKeyUsages::handle(): the count of each type, and the first rows that match the search.
func usedBy(c *webauth.Context, tx apiwrite.Querier, key int64, search string) (inertia.Props, error) {
	search = phpvalue.Trim(search)
	pattern := "%" + escapeLike.Replace(strings.ToLower(search)) + "%"
	source := func(kind string) func(uuid, _, _ string) string {
		return func(uuid, _, _ string) string { return c.RouteURL("source."+kind+".show", kind+"_app_uuid", uuid) }
	}
	counts, rows, matches := inertia.Props{}, []inertia.Props{}, 0
	for _, kind := range []struct {
		name, from, places string
		url                func(uuid, project, environment string) string
	}{
		{"Server", "servers r WHERE r.team_id=$1 AND r.private_key_id=$2 AND r.deleted_at IS NULL", "'',''",
			func(uuid, _, _ string) string { return c.RouteURL("server.show", "server_uuid", uuid) }},
		{"Application", "applications r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND r.private_key_id=$2 AND r.deleted_at IS NULL", "p.uuid,e.uuid",
			func(uuid, project, environment string) string {
				return c.RouteURL("project.application.configuration", "project_uuid", project, "environment_uuid", environment, "application_uuid", uuid)
			}},
		{"Cluster server", "nodes r WHERE r.team_id=$1 AND r.private_key_id=$2", "'',''",
			func(uuid, _, _ string) string { return c.RouteURL("node.show", "node_uuid", uuid) }},
		{"Cluster application", "node_workloads r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE r.team_id=$1 AND r.private_key_id=$2", "p.uuid,e.uuid",
			func(uuid, project, environment string) string {
				return c.RouteURL("project.cluster-application.show", "project_uuid", project, "environment_uuid", environment, "workload_uuid", uuid)
			}},
		{"Cluster stack", "node_stacks r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE r.team_id=$1 AND r.private_key_id=$2", "p.uuid,e.uuid",
			func(uuid, project, environment string) string {
				return c.RouteURL("project.cluster-stack.show", "project_uuid", project, "environment_uuid", environment, "stack_uuid", uuid)
			}},
		{"GitHub App", "github_apps r WHERE r.team_id=$1 AND r.private_key_id=$2", "'',''", source("github")},
		{"GitLab App", "gitlab_apps r WHERE r.team_id=$1 AND r.private_key_id=$2", "'',''", source("gitlab")},
		{"Gitea App", "gitea_apps r WHERE r.team_id=$1 AND r.private_key_id=$2", "'',''", source("gitea")},
	} {
		var all, found int
		if err := tx.QueryRowContext(c, "SELECT count(*), count(*) FILTER (WHERE LOWER(r.name) LIKE $3 ESCAPE '\\') FROM "+kind.from, c.Team.ID, key, pattern).Scan(&all, &found); err != nil {
			return nil, err
		}
		if all > 0 {
			counts = append(counts, inertia.Prop{Name: kind.name, Value: all})
		}
		if search == "" {
			found = all
		}
		matches += found
		missing := usedByLimit - len(rows)
		if found == 0 || missing <= 0 {
			continue
		}
		err := func() error {
			list, err := tx.QueryContext(c, "SELECT r.name,r.uuid,"+kind.places+" FROM "+kind.from+" AND ($3='' OR LOWER(r.name) LIKE $4 ESCAPE '\\') ORDER BY r.name LIMIT "+strconv.Itoa(missing),
				c.Team.ID, key, search, pattern)
			if err != nil {
				return err
			}
			defer list.Close()
			for list.Next() {
				var name, uuid, project, environment string
				if err := list.Scan(&name, &uuid, &project, &environment); err != nil {
					return err
				}
				rows = append(rows, inertia.P("type", kind.name, "name", name, "url", kind.url(uuid, project, environment)))
			}
			return list.Err()
		}()
		if err != nil {
			return nil, err
		}
	}
	return inertia.P("counts", counts, "matches", matches, "rows", rows), nil
}

func UpdatePrivateKey(c *webauth.Context) (*webauth.Response, error) {
	form := c.Form()
	in := apiwrite.Input{Map: apiwrite.M("name", form.Get("name"), "description", form.Get("description"), "newPrivateKey", form.Get("newPrivateKey"), "isGitRelated", form.Get("isGitRelated"))}
	messages := apiwrite.MessagesOf("combinedMessages()")
	messages["name.required"] = "The Name field is required."
	messages["newPrivateKey.string"] = "The Private Key must be a valid string."
	messages["attributes.newPrivateKey"] = "private key"
	var errs *apiwrite.Errors
	opened := false
	err := withKey(c, func(u *apiwrite.Unit, key *models.PrivateKey) error {
		opened = true
		if !c.Team.Admin() {
			return webauth.Forbidden
		}
		errs = in.Validate(messages, apiwrite.F("name", apiwrite.RulesOf("nameRules()")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
			apiwrite.F("newPrivateKey", "nullable|string"), apiwrite.F("isGitRelated", "nullable|boolean"))
		if errs.Any() {
			return nil
		}
		var description any
		if value := in.Get("description"); !apiwrite.Blank(value) {
			description = value
		}
		changes := apiwrite.M("name", in.Text("name"), "description", description)
		if private := in.Text("newPrivateKey"); phpvalue.Trim(private) != "" {
			changes.Set("private_key", private)
		}
		changes.Set("is_git_related", in.Boolean("isGitRelated", false))
		return models.Update(u.Ctx, key, changes)
	})
	if err != nil && !opened {
		return nil, err
	}
	c.RenderAs(c.Path("security.private-key.index"))
	if err != nil {
		if err := flashKeyError(c, err); err != nil {
			return nil, err
		}
		return keyList(c, nil)
	}
	if errs.Any() {
		return keyList(c, errs)
	}
	c.Flash("privateKeyUpdated", true)
	webshell.FlashToast(c, webshell.Toast("success", "Private key updated."))
	return keyList(c, nil)
}

func DeletePrivateKey(c *webauth.Context) (*webauth.Response, error) {
	used := false
	err := changeKey(c, func(u *apiwrite.Unit, key *models.PrivateKey) error {
		uses, err := usesOf(u, key.ID)
		if used = uses.any(); err != nil || used {
			return err
		}
		return models.Delete(u.Ctx, key)
	})
	if err != nil {
		return nil, err
	}
	if used {
		return c.JSON(200, inertia.P("deleted", false, "toast", webshell.HtmlToast("error", "This private key is currently used by a server, application, or Git app and cannot be deleted.")))
	}
	return c.JSON(200, inertia.P("deleted", true))
}

// revealAttempts is RevealPrivateKey::ATTEMPTS_PER_MINUTE.
const revealAttempts = 5

func RevealPrivateKey(c *webauth.Context) (*webauth.Response, error) {
	var props inertia.Props
	refused := func(password any, text string) inertia.Props {
		return inertia.P("key", nil, "passwordError", password, "toast", webshell.Toast("error", text))
	}
	err := changeKey(c, func(u *apiwrite.Unit, key *models.PrivateKey) error {
		allowed, wait, err := c.Limit("private-key-reveal:"+strconv.FormatInt(c.User.ID, 10), revealAttempts, 60)
		if err != nil {
			return err
		}
		if !allowed {
			props = refused(nil, "Too many attempts. Try again in "+strconv.FormatInt(wait, 10)+" seconds.")
			return nil
		}
		context := apiwrite.M("team_id", key.TeamID, "private_key_uuid", key.UUID, "private_key_name", key.Name)
		var wrong *webauth.Invalid
		if err := c.EnsurePassword(text(c.Form().Get("password"))); errors.As(err, &wrong) {
			props = refused(wrong.Errors[0].Message, "The provided password is incorrect.")
			return u.Audit("ui.private_key.reveal_failed", context, "warning")
		} else if err != nil {
			return err
		}
		props = inertia.P("key", key.PrivateKey.Text(u.Crypt))
		return u.Audit("ui.private_key.revealed", context)
	})
	if err != nil {
		return nil, err
	}
	return notStored(c, props)
}

// notStored is an answer with a secret, which no cache may keep.
func notStored(c *webauth.Context, props inertia.Props) (*webauth.Response, error) {
	response, err := c.JSON(200, props)
	if err == nil {
		response.Header.Set("Cache-Control", "no-store, private")
	}
	return response, err
}

func RotatePrivateKey(c *webauth.Context) (*webauth.Response, error) {
	kind := c.Form().Get("keyType")
	var opened *models.PrivateKey
	err := withKey(c, func(_ *apiwrite.Unit, key *models.PrivateKey) error {
		in := apiwrite.Input{Map: apiwrite.M()}
		if kind != nil {
			in.Set("keyType", kind)
		}
		if errs := in.Validate(nil, apiwrite.F("keyType", "required|in:"+strings.Join(slices.Clone(sshkeys.GeneratedTypes), ","))); errs.Any() {
			return webauth.Errors(errs)
		}
		if !c.Team.Admin() {
			return webauth.Forbidden
		}
		opened = key
		return nil
	})
	if err != nil {
		return nil, err
	}
	var refused privatekeys.Refusal
	switch err := privatekeys.Rotate(c, opened, text(kind)); {
	case errors.As(err, &refused) && (refused == privatekeys.NoServer || refused == privatekeys.Rotating):
		return c.JSON(200, inertia.P("toast", webshell.Toast("error", string(refused))))
	case err != nil:
		return nil, err
	}
	return c.JSON(200, inertia.P("toast", webshell.HtmlToast("success", "Key rotation started.")))
}

// ShowPrivateKey is the address of a key from before the keys had one page.
func ShowPrivateKey(c *webauth.Context) (*webauth.Response, error) {
	return c.Redirect(c.RouteURL("security.private-key.index")), nil
}
