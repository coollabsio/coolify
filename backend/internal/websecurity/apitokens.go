package websecurity

import (
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/apiwritecreds"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/scopes"
	"app/internal/webauth"
	"app/internal/webform"
)

const (
	userClass    = `App\Models\User`
	keepExpiry   = "keep"
	githubIssuer = "https://token.actions.githubusercontent.com"
	gitlabIssuer = "https://gitlab.com"
	maxTokenTTL  = 60 // minutes, TrustedPublisher::MAX_TOKEN_TTL_MINUTES
	// ownTokens finds the tokens of the user in the session team.
	ownTokens = "tokenable_type='" + userClass + "' AND tokenable_id=$1 AND team_id=$2"
)

var expirations = []struct {
	days  int
	label string
}{{7, "7 days"}, {30, "30 days"}, {60, "60 days"}, {90, "90 days"}, {365, "1 year"}}

func isoTime(rec *apiwrite.Record, column string) any {
	return format(rec, column, "2006-01-02T15:04:05-07:00")
}

func strs(value any) []string {
	out := []string{}
	if list, ok := value.([]any); ok {
		for _, item := range list {
			out = append(out, apiwrite.String(item))
		}
	}
	return out
}

func showAPITokens(c *webauth.Context) (*webauth.Response, error) {
	options, err := scopeOptions(c)
	if err != nil {
		return nil, err
	}
	allowed, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	labels, optionProps, labelProps := scopeLabels(options), []inertia.Props{}, inertia.Props{}
	for _, option := range options {
		optionProps = append(optionProps, option.props())
		if !option.header {
			labelProps = labelProps.With(option.value, option.label)
		}
	}
	expiry := []inertia.Props{}
	for _, choice := range expirations {
		expiry = append(expiry, inertia.P("value", strconv.Itoa(choice.days), "label", choice.label))
	}
	expiry = append(expiry, inertia.P("value", "", "label", "Never"))

	tokens, publishers := []inertia.Props{}, []inertia.Props{}
	var disabled any
	var audience string
	err = c.Write(func(u *apiwrite.Unit) error {
		settings, err := u.List("instance_settings", "id", "id=0")
		if err != nil {
			return err
		}
		if len(settings) == 0 {
			return webauth.NotFound
		}
		audience = notify.BaseURL(settings[0])
		if !apiwrite.Bool(settings[0].Get("is_api_enabled")) {
			disabled = inertia.P("isInstanceAdmin", c.User.InstanceAdmin(), "settingsUrl", c.Path("settings.advanced"))
		}
		// Tokens of trusted publishers live for minutes. The page shows only their number.
		list, err := u.List("personal_access_token", "created_at DESC", ownTokens+" AND trusted_publisher_id IS NULL", c.User.ID, strconv.FormatInt(c.Team.ID, 10))
		if err != nil {
			return err
		}
		for _, token := range list {
			props, err := tokenProps(c, token, labels)
			if err != nil {
				return err
			}
			tokens = append(tokens, props)
		}
		owned, err := u.List("trusted_publisher", "created_at DESC, id DESC", "user_id=$1 AND team_id=$2", c.User.ID, c.Team.ID)
		if err != nil {
			return err
		}
		for _, publisher := range owned {
			props, err := publisherProps(c, u, publisher)
			if err != nil {
				return err
			}
			publishers = append(publishers, props)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	holds := allowed.HoldsSomewhere
	return render(c, "Security/ApiTokens", "API Tokens", inertia.P(
		"apiDisabled", disabled, "canCreate", true,
		"canUse", inertia.P("root", holds("root"), "write", holds("write"), "deploy", holds("deploy"), "terminal", c.Team.Admin(), "sensitive", holds("read:sensitive"),
			"delete", holds("delete"), "teamScope", allowed.WholeTeam()),
		"expirationOptions", expiry, "scopeOptions", optionProps, "scopeLabels", labelProps, "tokens", tokens, "trustedPublishers", publishers,
		"publisherDefaults", inertia.P("audience", audience, "issuers", inertia.P("github", githubIssuer, "gitlab", gitlabIssuer), "maxTokenTtlMinutes", maxTokenTTL),
		"urls", inertia.P("store", c.Path("security.api-tokens.store"), "storePublisher", c.Path("security.api-tokens.publishers.store")),
	), nil)
}

func tokenProps(c *webauth.Context, token *apiwrite.Record, labels map[string]string) (inertia.Props, error) {
	id, saved := token.ID(), savedScopes(token.Get("scopes"))
	search := append([]string{token.Text("name")}, strs(token.Get("abilities"))...)
	selected := []string{}
	var shown, summary any
	if saved == nil {
		search = append(search, "All resources in the team")
	} else {
		list, kinds, counts := []inertia.Props{}, []string{}, map[string]int{}
		for _, scope := range saved {
			label, ok := labels[scope.key()]
			if !ok {
				label = "Unavailable " + scope.kind
			}
			list = append(list, inertia.P("type", scope.kind, "label", label))
			if scope.known() {
				selected = append(selected, scope.key())
				if ok && label != "" && label != "0" {
					search = append(search, label)
				}
			}
		}
		slices.SortStableFunc(list, compareScopes)
		for _, scope := range list {
			kind := scope.Get("type").(string)
			if counts[kind]++; counts[kind] == 1 {
				kinds = append(kinds, kind)
			}
		}
		for i, kind := range kinds {
			kinds[i] = fmt.Sprintf("%d %s", counts[kind], plural(counts[kind], kind))
		}
		shown, summary = list, strings.Join(kinds, ", ")
	}
	raw, err := apiwrite.Encode(token.Get("scopes"))
	if err != nil {
		return nil, err
	}
	permissions := []string{"read"}
	if token.Get("abilities") != nil {
		permissions = strs(token.Get("abilities"))
	}
	slices.Sort(permissions)
	mode := "selected"
	if saved == nil {
		mode = "team"
	}
	var expires any = "Never"
	keep := "Never"
	if at, ok := at(token, "expires_at"); ok {
		keep = at.Format(time.DateOnly)
		if expires = keep; at.Before(c.App.Now()) {
			expires, keep = nil, "expired "+keep
		}
	}
	url := func(action string) string {
		return c.Path("security.api-tokens."+action, "token_id", strconv.FormatInt(id, 10))
	}
	return inertia.P("id", id, "name", token.Get("name"), "isPaused", token.Get("paused_at") != nil, "abilities", strs(token.Get("abilities")), "scopes", shown,
		"scopesKey", fmt.Sprintf("%x", md5.Sum(raw)), "scopeSummary", summary, "lastUsed", ago(c, token, "last_used_at", "Never"), "createdAt", format(token, "created_at", time.DateOnly),
		"expires", expires, "isOwn", true,
		"editValues", inertia.P("id", id, "description", token.Get("name"), "permissions", permissions, "scopeMode", mode, "selectedScopes", selected,
			"expiresInDays", keepExpiry, "keepLabel", "Keep current ("+keep+")"),
		"search", lower(search), "urls", inertia.P("update", url("update"), "pause", url("pause"), "roll", url("roll"), "revoke", url("revoke"))), nil
}

func publisherProps(c *webauth.Context, u *apiwrite.Unit, publisher *apiwrite.Record) (inertia.Props, error) {
	var active int
	err := u.Tx.QueryRowContext(c, "SELECT count(*) FROM personal_access_tokens WHERE trusted_publisher_id=$1 AND expires_at>$2::timestamp", publisher.ID(), u.Now().Format(time.DateTime)).Scan(&active)
	if err != nil {
		return nil, err
	}
	summary := "All resources in the team"
	if list, ok := publisher.Get("scopes").([]any); ok {
		summary = strconv.Itoa(len(list)) + " selected"
	}
	id := publisher.ID()
	return inertia.P("id", id, "name", publisher.Get("name"), "issuer", publisher.Get("issuer"), "subject", publisher.Get("subject"), "claims", object(publisher.Get("claims")),
		"abilities", strs(publisher.Get("abilities")), "scopeSummary", summary, "tokenTtlMinutes", publisher.Get("token_ttl_minutes"), "audience", publisher.Get("audience"),
		"lastUsed", ago(c, publisher, "last_used_at", "never"), "activeTokens", active, "activeTokensLabel", plural(active, "token"),
		"destroyUrl", c.Path("security.api-tokens.publishers.destroy", "publisher_id", strconv.FormatInt(id, 10))), nil
}

// tokenAccess has the checked fields of a token form.
type tokenAccess struct {
	description string
	permissions []string
	scopes      any // []any for the scopes column, or nil for the whole team
	expiry      string
}

func (a tokenAccess) abilities() []any {
	out := []any{}
	for _, permission := range a.permissions {
		out = append(out, permission)
	}
	return out
}

// checkAccess is ApiTokenController::validatedAccess(): the rules of the fields, and then whether the user has the access
// that the token gets.
func checkAccess(c *webauth.Context, editing, publisher bool) (tokenAccess, error) {
	in := c.Form().Only("description", "expiresInDays", "permissions", "scopeMode", "selectedScopes")
	if in.Get("selectedScopes") == nil {
		in.Set("selectedScopes", []any{})
	}
	if publisher {
		in.Set("expiresInDays", nil)
	}
	days := []string{}
	for _, choice := range expirations {
		days = append(days, strconv.Itoa(choice.days))
	}
	if editing {
		days = append(days, keepExpiry)
	}
	errs := in.Validate(apiwrite.Messages{"selectedScopes.required": "Select at least one project, environment, resource, or server."},
		apiwrite.F("description", "required|min:3|max:255"), apiwrite.F("expiresInDays", "nullable", "in:"+strings.Join(days, ",")),
		apiwrite.F("permissions", "required|array|min:1"),
		apiwrite.F("permissions.*", "required", "string", "in:read,read:sensitive,write,write:sensitive,deploy,delete,root,terminal"),
		apiwrite.F("scopeMode", "required", "in:team,selected"),
		apiwrite.F("selectedScopes", "exclude_unless:scopeMode,selected", "required", "array", "min:1"),
		apiwrite.F("selectedScopes.*", "string", `regex:/^(project|environment|resource|server):[A-Za-z0-9_-]+$/`))
	if errs.Any() {
		return tokenAccess{}, webauth.Errors(errs)
	}
	out := tokenAccess{description: in.Text("description"), permissions: strs(in.Get("permissions")), expiry: in.Text("expiresInDays")}
	slices.Sort(out.permissions)
	var stored []byte
	if in.Text("scopeMode") == "selected" {
		options, err := scopeOptions(c)
		if err != nil {
			return out, err
		}
		selected, err := selectedScopes(c, withoutCovered(options, strs(in.Get("selectedScopes"))))
		if err != nil {
			return out, err
		}
		if stored, err = apiwrite.Encode(selected); err != nil {
			return out, err
		}
		out.scopes = selected
	}
	admin := c.Team.Admin()
	if slices.Contains(out.permissions, "write:sensitive") && !admin {
		return out, webform.Refusal("You do not have permission to give tokens write:sensitive permissions.")
	}
	if slices.Contains(out.permissions, "terminal") {
		if !admin {
			return out, webform.Refusal("You do not have permission to give tokens terminal permissions.")
		}
		if len(out.permissions) != 1 {
			return out, webform.Refusal("A terminal token must have only the terminal permission.")
		}
	}
	held, err := access.UserHolds(c, c.App.DB, c.User.ID, c.Team.ID, out.permissions, stored)
	if err == nil && !held {
		err = webform.Refusal("A token cannot have more access than you have. Choose fewer permissions or narrower projects, environments, resources, or servers.")
	}
	return out, err
}

// selectedScopes is parseSelectedScopes(): the scopes for the column, after a check that each one is in the team.
func selectedScopes(c *webauth.Context, selected []string) ([]any, error) {
	allowed, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, value := range selected {
		kind, uuid, _ := strings.Cut(value, ":")
		found := true
		if kind == "server" {
			if !allowed.WholeTeam() {
				return nil, webform.Refusal("Only users with access to the whole team can limit a token to servers.")
			}
			err = c.App.DB.QueryRowContext(c, "SELECT EXISTS(SELECT 1 FROM servers WHERE team_id=$1 AND uuid=$2 AND deleted_at IS NULL)", c.Team.ID, uuid).Scan(&found)
		} else if _, err = scopes.Resolve(c, c.App.DB, c.Team.ID, kind, uuid); errors.Is(err, sql.ErrNoRows) {
			found, err = false, nil
		}
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, webform.Refusal("A selected project, environment, resource, or server does not exist in this team.")
		}
		out = append(out, apiwrite.M("scope", kind, "uuid", uuid))
	}
	return out, nil
}

// refuse is errorToast(): the text of an exception, with status 200. Field errors stay a 422.
func refuse(c *webauth.Context, err error) (*webauth.Response, error) {
	var refusal webform.Refusal
	if !errors.As(err, &refusal) {
		return nil, err
	}
	return c.JSON(200, inertia.P("failed", true, "toast", webform.ToastJSON("error", webform.Escape(string(refusal)))))
}

func succeed(c *webauth.Context, text string) (*webauth.Response, error) {
	return c.JSON(200, inertia.P("toast", webform.ToastJSON("success", text)))
}

// expiresAt is limitTerminalTokenExpiry() after now()->addDays(). A terminal token can run commands on servers, so it
// always expires after at most 90 days.
func expiresAt(now time.Time, access tokenAccess, current any) any {
	if access.expiry != keepExpiry {
		current = nil
		if days, err := strconv.Atoi(access.expiry); err == nil {
			current = now.AddDate(0, 0, days)
		}
	}
	if !slices.Contains(access.permissions, "terminal") {
		return current
	}
	limit := now.AddDate(0, 0, 90)
	if at, ok := current.(time.Time); ok && !at.After(limit) {
		return at
	}
	return limit
}

func storeAPIToken(c *webauth.Context) (*webauth.Response, error) {
	access, err := checkAccess(c, false, false)
	if err != nil {
		return refuse(c, err)
	}
	secret, plain := apiwritecreds.NewTokenSecret(), ""
	err = c.Write(func(u *apiwrite.Unit) error {
		token, err := u.Create("personal_access_token", apiwrite.M("tokenable_type", userClass, "tokenable_id", c.User.ID, "name", access.description,
			"token", hashed(secret), "abilities", access.abilities(), "expires_at", expiresAt(u.Now(), access, nil), "team_id", strconv.FormatInt(c.Team.ID, 10), "scopes", access.scopes))
		if err != nil {
			return err
		}
		plain = strconv.FormatInt(token.ID(), 10) + "|" + secret
		return u.Audit("ui.api_token.created", apiwrite.M("team_id", c.Team.ID, "api_token_name", access.description, "abilities", access.abilities(),
			"scopes", access.scopes, "expires_at", isoTime(token, "expires_at")))
	})
	if err != nil {
		return nil, err
	}
	// Keep the number before the "|": the API finds the token by it.
	return notStored(c, inertia.P("token", plain))
}

func hashed(secret string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(secret))) }

// withToken finds a token of the user in the session team.
func withToken(c *webauth.Context, fn func(u *apiwrite.Unit, token *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		id, err := strconv.ParseInt(c.Params["token_id"], 10, 64)
		if err != nil {
			return webauth.NotFound
		}
		token, err := u.Load("personal_access_token", ownTokens+" AND id=$3", c.User.ID, strconv.FormatInt(c.Team.ID, 10), id)
		if err != nil {
			return err
		}
		if token == nil {
			return webauth.NotFound
		}
		return fn(u, token)
	})
}

func updateAPIToken(c *webauth.Context) (*webauth.Response, error) {
	err := withToken(c, func(u *apiwrite.Unit, token *apiwrite.Record) error {
		access, err := checkAccess(c, true, false)
		if err != nil {
			return err
		}
		before := apiwrite.M("abilities", token.Get("abilities"), "scopes", token.Get("scopes"), "expires_at", isoTime(token, "expires_at"))
		var current any
		if at, ok := at(token, "expires_at"); ok {
			current = at
		}
		expires := expiresAt(u.Now(), access, current)
		changes := apiwrite.M("name", access.description, "abilities", access.abilities(), "scopes", access.scopes)
		if access.expiry != keepExpiry || expires != current {
			// A new expiry date needs a new warning.
			changes.Set("expires_at", expires)
			changes.Set("api_token_expiration_warning_sent_at", nil)
		}
		if err := token.Fill(changes); err != nil {
			return err
		}
		if err := u.Save(token); err != nil {
			return err
		}
		return u.Audit("ui.api_token.updated", apiwrite.M("team_id", c.Team.ID, "api_token_name", token.Get("name"), "before", before,
			"after", apiwrite.M("abilities", access.abilities(), "scopes", access.scopes, "expires_at", isoTime(token, "expires_at"))))
	})
	if err != nil {
		return refuse(c, err)
	}
	return succeed(c, "API token updated.")
}

func pauseAPIToken(c *webauth.Context) (*webauth.Response, error) {
	paused := c.Form().Boolean("paused", false)
	err := withToken(c, func(u *apiwrite.Unit, token *apiwrite.Record) error {
		// The browser sends the wanted state, so an old page cannot resume a token that another page paused.
		if (token.Get("paused_at") != nil) == paused {
			return nil
		}
		var at any
		event := "ui.api_token.resumed"
		if paused {
			at, event = u.Now(), "ui.api_token.paused"
		}
		if err := token.Set("paused_at", at); err != nil {
			return err
		}
		if err := u.Save(token); err != nil {
			return err
		}
		return u.Audit(event, apiwrite.M("team_id", c.Team.ID, "api_token_name", token.Get("name")))
	})
	if err != nil {
		return nil, err
	}
	if paused {
		return succeed(c, "API token paused.")
	}
	return succeed(c, "API token resumed.")
}

func rollAPIToken(c *webauth.Context) (*webauth.Response, error) {
	secret, plain := apiwritecreds.NewTokenSecret(), ""
	err := withToken(c, func(u *apiwrite.Unit, token *apiwrite.Record) error {
		if err := token.Fill(apiwrite.M("token", hashed(secret), "last_used_at", nil)); err != nil {
			return err
		}
		if err := u.Save(token); err != nil {
			return err
		}
		plain = strconv.FormatInt(token.ID(), 10) + "|" + secret
		return u.Audit("ui.api_token.rolled", apiwrite.M("team_id", token.Raw("team_id"), "api_token_name", token.Get("name")))
	})
	if err != nil {
		return nil, err
	}
	return notStored(c, inertia.P("token", plain))
}

func revokeAPIToken(c *webauth.Context) (*webauth.Response, error) {
	err := withToken(c, func(u *apiwrite.Unit, token *apiwrite.Record) error {
		if err := u.Delete(token); err != nil {
			return err
		}
		return u.Audit("ui.api_token.revoked", apiwrite.M("team_id", c.Team.ID, "api_token_name", token.Get("name")))
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(200, []any{})
}

func storePublisher(c *webauth.Context) (*webauth.Response, error) {
	access, err := checkAccess(c, false, true)
	if err != nil {
		return refuse(c, err)
	}
	in := c.Form().Only("issuerPreset", "customIssuer", "audience", "subject", "claims", "tokenTtlMinutes")
	errs := in.Validate(apiwrite.Messages{"subject.not_regex": "The subject must not match every workflow."},
		apiwrite.F("issuerPreset", "required", "in:github,gitlab,custom"),
		apiwrite.F("customIssuer", "exclude_unless:issuerPreset,custom", "required", "string", "max:255", "starts_with:https://",
			apiwrite.SafeURL(c, c.App.Write.HTTP, outbound.Rule{}, c.RouteURL("settings.advanced"))),
		apiwrite.F("audience", "required|string|max:255"), apiwrite.F("subject", "required", "string", "max:255", `not_regex:/^\*+$/`),
		apiwrite.F("claims", "nullable|string|max:2000"), apiwrite.F("tokenTtlMinutes", "required|integer|min:1|max:"+strconv.Itoa(maxTokenTTL)))
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	claims, err := parseClaims(in.Text("claims"))
	if err != nil {
		return nil, err
	}
	if slices.Contains(access.permissions, "root") || slices.Contains(access.permissions, "terminal") {
		return refuse(c, webform.Refusal("A trusted publisher cannot issue tokens with root or terminal permissions."))
	}
	issuer := map[string]any{"github": githubIssuer, "gitlab": gitlabIssuer, "custom": in.Get("customIssuer")}[in.Text("issuerPreset")]
	err = c.Write(func(u *apiwrite.Unit) error {
		publisher, err := u.Create("trusted_publisher", apiwrite.M("issuer", issuer, "audience", in.Get("audience"), "subject", in.Get("subject"), "claims", claims,
			"token_ttl_minutes", apiwrite.Int(in.Get("tokenTtlMinutes")), "user_id", c.User.ID, "team_id", c.Team.ID, "name", access.description,
			"abilities", access.abilities(), "scopes", access.scopes))
		if err != nil {
			return err
		}
		return u.Audit("ui.trusted_publisher.created", apiwrite.M("team_id", c.Team.ID, "trusted_publisher_uuid", publisher.UUID(), "trusted_publisher_name", publisher.Get("name"),
			"issuer", issuer, "subject", in.Get("subject"), "claims", claims, "abilities", access.abilities(), "scopes", access.scopes))
	})
	if err != nil {
		return nil, err
	}
	return succeed(c, "Trusted publisher created.")
}

const claimName = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.:-"

// parseClaims reads the extra claims of a publisher, one name=value for each line. It gives nil without claims.
func parseClaims(text string) (any, error) {
	claims := apiwrite.M()
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("\n\r\v\f\u0085  ", r) }) {
		if line = phpvalue.Trim(line); line == "" {
			continue
		}
		name, value, _ := strings.Cut(line, "=")
		name, value = phpvalue.Trim(name), phpvalue.Trim(value)
		if name == "" || strings.Trim(name, claimName) != "" || value == "" || name == "sub" {
			return nil, webauth.Fail("claims", "Write each claim as name=value on its own line. Set the subject in the Subject field.")
		}
		claims.Set(name, value)
	}
	if claims.Len() == 0 {
		return nil, nil
	}
	return claims, nil
}

func destroyPublisher(c *webauth.Context) (*webauth.Response, error) {
	err := c.Write(func(u *apiwrite.Unit) error {
		id, err := strconv.ParseInt(c.Params["publisher_id"], 10, 64)
		if err != nil {
			return webauth.NotFound
		}
		publisher, err := u.Load("trusted_publisher", "user_id=$1 AND team_id=$2 AND id=$3", c.User.ID, c.Team.ID, id)
		if err != nil {
			return err
		}
		if publisher == nil {
			return webauth.NotFound
		}
		// The issued tokens stop working at once.
		if _, err := u.Tx.ExecContext(c, "DELETE FROM personal_access_tokens WHERE trusted_publisher_id=$1", id); err != nil {
			return err
		}
		if err := u.Delete(publisher); err != nil {
			return err
		}
		return u.Audit("ui.trusted_publisher.deleted", apiwrite.M("team_id", c.Team.ID, "trusted_publisher_uuid", publisher.UUID(), "trusted_publisher_name", publisher.Get("name")))
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(200, []any{})
}
