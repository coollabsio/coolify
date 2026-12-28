package variables

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/secretmanager"
	"app/internal/webauth"
	"app/models"
)

const secretProviders = "provider IN ('doppler','infisical','vault')"

func providerName(provider string) string {
	switch provider {
	case "vault":
		return "HashiCorp Vault"
	case "doppler", "infisical":
		return phpvalue.UCFirst(provider)
	default:
		return provider
	}
}

// dopplerType is dopplerTokenType().
func dopplerType(p *resources.Page, token *models.IntegrationToken) any {
	switch secret := token.Token.Text(p.Unit.Crypt); {
	case token.Provider != "doppler":
	case strings.HasPrefix(secret, "dp.st."):
		return "service"
	case strings.HasPrefix(secret, "dp.sa."):
		return "service_account"
	}
	return nil
}

func hasSecrets(token *models.IntegrationToken) bool {
	return slices.Contains(names(token.Capabilities.Decode()), "secrets")
}

// sources gives the sources of the resource by name, without the ones that lost their token.
func sources(p *resources.Page) (map[string]*secretmanager.Source, []string, error) {
	links, err := models.List[models.SecretManagerLink](p.Unit.Ctx, "name", "resourceable_type=$1 AND resourceable_id=$2", p.Record.Model.Class, p.Record.ID())
	if err != nil {
		return nil, nil, err
	}
	found, order := map[string]*secretmanager.Source{}, []string{}
	for _, link := range links {
		name := link.Name
		source, err := secretmanager.Find(p.Unit, p.Record, p.TeamID, name)
		if err != nil {
			return nil, nil, err
		}
		if source != nil && found[name] == nil {
			found[name], order = source, append(order, name)
		}
	}
	return found, order, nil
}

func defaultSource(p *resources.Page) (*secretmanager.Source, error) {
	return secretmanager.Find(p.Unit, p.Record, p.TeamID, secretmanager.Default)
}

func secretManagerProps(p *resources.Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	linked, order, err := sources(p)
	if err != nil {
		return nil, err
	}
	all, err := models.ListOwned[models.IntegrationToken](p.Unit.Ctx, p.TeamID, "id", secretProviders)
	if err != nil {
		return nil, err
	}
	hasTokens, tokens := false, []inertia.Props{}
	for _, token := range all {
		isLinked := slices.ContainsFunc(slices.Collect(maps.Values(linked)), func(s *secretmanager.Source) bool { return s.Token.ID == token.ID })
		if !hasSecrets(token) || !resourcepage.UsesTeamCredentials(p) && !isLinked {
			continue
		}
		hasTokens = true
		if update {
			tokens = append(tokens, inertia.P("value", token.UUID, "label", token.Name+" ("+providerName(token.Provider)+")"))
		}
	}
	link, others := any(nil), []inertia.Props{}
	for _, name := range order {
		source := linked[name]
		if name != secretmanager.Default {
			others = append(others, inertia.P("uuid", source.Link.UUID, "name", name, "providerName", providerName(source.Token.Provider), "tokenName", source.Token.Name, "reference", secretmanager.Reference(name, "KEY")))
			continue
		}
		uuid, settings := any(nil), any(apiwrite.M())
		if update {
			uuid = source.Token.UUID
			if saved := source.Link.Settings.Decode(); saved != nil {
				settings = saved
			}
		}
		link = inertia.P("tokenUuid", uuid, "provider", source.Token.Provider, "providerName", providerName(source.Token.Provider), "tokenName", source.Token.Name,
			"dopplerTokenType", dopplerType(p, source.Token), "summary", source.Summary(), "settings", settings)
	}
	return inertia.P(
		"canUpdate", update, "canUseTeamCredentials", resourcepage.UsesTeamCredentials(p), "canViewIntegrationTokens", p.Team.Admin(),
		"integrationTokensUrl", p.Path("security.integration-tokens"), "hasTokens", hasTokens, "tokens", tokens, "link", link, "otherSources", others,
		"urls", resourcepage.Links(p, "secret-manager.", nil, "token", "settings", "remove", "keys", "reference", "import"),
	), nil
}

func auditSecrets(p *resources.Page, action string, context ...any) error {
	kind := p.Record.Model.Type
	return p.Unit.Audit("ui."+kind+".secret_manager."+action, apiwrite.M(append([]any{"team_id", p.TeamID, kind + "_uuid", p.Record.UUID(), kind + "_name", p.Record.Get("name")}, context...)...))
}

// filled is array_filter($settings, fn ($value) => filled($value)) ?: null.
func filled(settings *apiwrite.Map) any {
	out := apiwrite.M()
	if settings != nil {
		for _, key := range settings.Keys() {
			if value := settings.Get(key); !apiwrite.Blank(value) {
				out.Set(key, value)
			}
		}
	}
	if out.Len() == 0 {
		return nil
	}
	return out
}

func LinkToken(p *resources.Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("integration_token_uuid", "required|string"), apiwrite.F("settings", "nullable|array")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	found, err := models.ListOwned[models.IntegrationToken](p.Unit.Ctx, p.TeamID, "id", "uuid=$2 AND "+secretProviders, in.Text("integration_token_uuid"))
	if err != nil {
		return nil, err
	}
	if len(found) == 0 || !hasSecrets(found[0]) {
		return resources.Toasts(p.Context, nil)
	}
	token := found[0]
	source, err := defaultSource(p)
	if err != nil {
		return nil, err
	}
	var settings *apiwrite.Map
	if source != nil && source.Token.Provider == token.Provider && dopplerType(p, source.Token) == dopplerType(p, token) {
		settings, _ = source.Link.Settings.Decode().(*apiwrite.Map)
		if in.Has("settings") {
			settings, _ = in.Get("settings").(*apiwrite.Map)
		}
	}
	if settings == nil {
		settings = apiwrite.M()
	}
	// The settings are optional while the user selects the token.
	rules, allowed := []apiwrite.FieldRules{}, apiwrite.M()
	for _, rule := range secretmanager.SettingRules(token.Provider, token.Token.Text(p.Unit.Crypt)) {
		rules = append(rules, apiwrite.F(rule.Name, "nullable|string"))
		if key := strings.TrimPrefix(rule.Name, "settings."); settings.Has(key) {
			allowed.Set(key, settings.Get(key))
		}
	}
	if errs := (apiwrite.Input{Map: apiwrite.M("settings", settings)}).Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !resourcepage.UsesTeamCredentials(p) {
		return resources.Error(p.Context, "This action is unauthorized.")
	}
	attributes := apiwrite.M("integration_token_id", token.ID, "settings", filled(allowed))
	if source != nil {
		err = models.Update(p.Unit.Ctx, source.Link, attributes)
	} else {
		attributes.Set("name", secretmanager.Default)
		attributes.Set("resourceable_type", p.Record.Model.Class)
		attributes.Set("resourceable_id", p.Record.ID())
		_, err = models.Create[models.SecretManagerLink](p.Unit.Ctx, attributes)
	}
	if err != nil {
		return resourcepage.Caught(p, err)
	}
	if err := auditSecrets(p, "source_updated", "source", secretmanager.Default, "integration_token_uuid", token.UUID, "provider", token.Provider); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Secret manager source saved. References resolve at the next deployment.")
}

func SaveSecretSettings(p *resources.Page) (*webauth.Response, error) {
	if !resourcepage.UsesTeamCredentials(p) {
		return nil, webauth.Forbidden
	}
	source, err := defaultSource(p)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return resources.Toasts(p.Context, nil)
	}
	in, rules := p.Form(), secretmanager.SettingRules(source.Token.Provider, source.Token.Token.Text(p.Unit.Crypt))
	if errs := in.Validate(nil, append([]apiwrite.FieldRules{apiwrite.F("settings", "nullable|array")}, rules...)...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	sent, _ := in.Get("settings").(*apiwrite.Map)
	// validated() has only the settings with a rule. Without rules it has them all.
	settings := sent
	if len(rules) > 0 {
		settings = apiwrite.M()
		for _, rule := range rules {
			if key := strings.TrimPrefix(rule.Name, "settings."); sent != nil && sent.Has(key) {
				settings.Set(key, sent.Get(key))
			}
		}
	}
	if err := models.Update(p.Unit.Ctx, source.Link, apiwrite.M("settings", filled(settings))); err != nil {
		return resourcepage.Caught(p, err)
	}
	if err := auditSecrets(p, "settings_updated"); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Secret manager settings saved.")
}

func RemoveSource(p *resources.Page) (*webauth.Response, error) {
	source, err := defaultSource(p)
	if err != nil {
		return nil, err
	}
	uuid, provider := any(nil), any(nil)
	if source != nil {
		uuid, provider = source.Token.UUID, source.Token.Provider
		if err := models.Delete(p.Unit.Ctx, source.Link); err != nil {
			return resourcepage.Caught(p, err)
		}
	}
	if err := auditSecrets(p, "source_removed", "source", secretmanager.Default, "integration_token_uuid", uuid, "provider", provider); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Secret manager source removed. Existing {{vault.*}} references will fail the next deployment until they are removed too.")
}

// fetchError is a failure at the provider. Its text goes to the user.
type fetchError struct{ error }

func fetch(p *resources.Page, source *secretmanager.Source) ([]string, error) {
	secrets, err := source.Fetch(p.RouteURL("settings.advanced"))
	if err != nil {
		return nil, fetchError{err}
	}
	return append([]string{}, secretmanager.Keys(secrets)...), nil
}

// fetched is caught() for an error of fetch().
func fetched(p *resources.Page, prefix string, err error) (*webauth.Response, error) {
	if failure, ok := errors.AsType[fetchError](err); ok {
		return resources.Error(p.Context, prefix+phpvalue.EscapeHTML(failure.Error()))
	}
	return resourcepage.Caught(p, err)
}

func values(p *resources.Page) remote.RedisCache {
	return remote.RedisCache{Values: p.App.Redis, Prefix: p.App.CachePrefix}
}

func browsedKey(p *resources.Page, source *secretmanager.Source) string {
	return "env-section:secret-manager-keys:" + strconv.FormatInt(p.User.ID, 10) + ":" + strconv.FormatInt(source.Link.ID, 10) + ":" + strconv.FormatInt(source.Link.IntegrationTokenID, 10)
}

func BrowseKeys(p *resources.Page) (*webauth.Response, error) {
	source, err := defaultSource(p)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return p.JSON(http.StatusOK, inertia.P("keys", []string{}, "invalid", []string{}))
	}
	keys, err := fetch(p, source)
	if err != nil {
		return fetched(p, "Could not fetch keys: ", err)
	}
	if err := auditSecrets(p, "keys_viewed", "source", source.Name(), "key_count", len(keys)); err != nil {
		return nil, err
	}
	if err := values(p).PutValue(p, browsedKey(p, source), keys, 30*time.Minute); err != nil {
		return nil, err
	}
	invalid := []string{}
	for _, key := range keys {
		if !envvars.ValidKey(key) {
			invalid = append(invalid, key)
		}
	}
	return p.JSON(http.StatusOK, inertia.P("keys", keys, "invalid", invalid))
}

func texts(list *phpserialize.Value) []string {
	out := []string{}
	for _, item := range list.Items() {
		if text, ok := item.Value.Str(); ok {
			out = append(out, text)
		}
	}
	return out
}

func AddReference(p *resources.Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("key", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	key := in.Text("key")
	source, err := defaultSource(p)
	if err != nil {
		return nil, err
	}
	known := []string{}
	if source != nil {
		list, err := values(p).GetValue(p, browsedKey(p, source))
		if err != nil {
			return nil, err
		}
		if list != nil {
			known = texts(list)
		}
	}
	if !slices.Contains(known, key) {
		return resources.Toasts(p.Context, nil)
	}
	if !envvars.ValidKey(key) {
		return resources.Error(p.Context, phpvalue.EscapeHTML(key+" is not a valid variable name."))
	}
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	if existing, err := owner.Find(key, false); err != nil {
		return nil, err
	} else if existing != nil {
		return resources.Error(p.Context, phpvalue.EscapeHTML("A variable with the key "+key+" already exists."))
	}
	if _, err := owner.Create(apiwrite.M("key", key, "value", secretmanager.Reference(secretmanager.Default, key))); err != nil {
		return resourcepage.Caught(p, err)
	}
	if err := auditSecrets(p, "reference_created", "source", secretmanager.Default, "secret_key", key); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Added "+phpvalue.EscapeHTML(key)+" as {{vault."+phpvalue.EscapeHTML(key)+"}}.")
}

func ImportKeys(p *resources.Page) (*webauth.Response, error) {
	source, err := defaultSource(p)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return resources.Toasts(p.Context, nil)
	}
	keys, err := fetch(p, source)
	if err != nil {
		return fetched(p, "", err)
	}
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	stored, err := owner.List(false)
	if err != nil {
		return nil, err
	}
	imported, skipped := []string{}, []string{}
	for _, key := range keys {
		if !envvars.ValidKey(key) {
			skipped = append(skipped, key)
			continue
		}
		if slices.ContainsFunc(stored, func(variable *models.EnvironmentVariable) bool { return variable.Key == key }) {
			continue
		}
		if _, err := owner.Create(apiwrite.M("key", key, "value", secretmanager.Reference(source.Name(), key))); err != nil {
			return resourcepage.Caught(p, err)
		}
		imported = append(imported, key)
	}
	if err := auditSecrets(p, "references_imported", "source", source.Name(), "key_count", len(imported), "secret_keys", imported, "skipped_key_count", len(skipped)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, importResult(imported, skipped))
}

func importResult(imported, skipped []string) string {
	if len(imported) == 0 && len(skipped) == 0 {
		return "All remote keys already exist as variables."
	}
	message := "No keys imported."
	if len(imported) > 0 {
		message = fmt.Sprintf("Imported %d keys as {{vault.KEY}} references.", len(imported))
	}
	if len(skipped) == 0 {
		return message
	}
	var shown []string
	for _, key := range skipped[:min(10, len(skipped))] {
		shown = append(shown, phpvalue.EscapeHTML(key))
	}
	list := strings.Join(shown, ", ")
	if more := len(skipped) - len(shown); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	if len(skipped) == 1 {
		return message + " Skipped 1 key that is not a valid variable name: " + list + "."
	}
	return fmt.Sprintf("%s Skipped %d keys that are not valid variable names: %s.", message, len(skipped), list)
}

// VaultKeys is fetchSecretManagerKeys(): the key names for the autocomplete, cached and rate limited.
func VaultKeys(p *resources.Page) (*webauth.Response, error) {
	answer := func(keys []string) (*webauth.Response, error) { return p.JSON(http.StatusOK, inertia.P("keys", keys)) }
	refuse := func(message string) (*webauth.Response, error) {
		return p.JSON(http.StatusTooManyRequests, inertia.P("message", message))
	}
	source, err := defaultSource(p)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return answer([]string{})
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	var updated any
	if source.Token.UpdatedAt != nil {
		updated = source.Token.UpdatedAt.Unix()
	}
	settings := source.Link.Settings.Decode()
	if m, ok := settings.(*phpvalue.Map); ok {
		settings = phpArray(m)
	}
	state := php.EncodeJSON(php.List(int(source.Link.IntegrationTokenID), settings, updated))
	cacheKey := fmt.Sprintf("secret-manager-keys:%d:%x", source.Link.ID, sha256.Sum256([]byte(state)))
	cached, err := values(p).GetValue(p, cacheKey)
	if err != nil {
		return nil, err
	}
	if cached != nil && cached.Kind() == phpserialize.Array {
		return answer(texts(cached))
	}
	allowed, wait, err := p.Limit("secret-manager-keys:user:"+strconv.FormatInt(p.User.ID, 10), 10, 60)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return refuse(fmt.Sprintf("Too many secret manager key requests. Try again in %d seconds.", wait))
	}
	keys, err := fetch(p, source)
	if err != nil {
		return refuse("Unable to fetch secret manager keys.")
	}
	if err := values(p).PutValue(p, cacheKey, keys, time.Minute); err != nil {
		return nil, err
	}
	return answer(keys)
}

func phpArray(m *phpvalue.Map) *php.Array {
	out := php.NewArray()
	for _, key := range m.Keys() {
		out.Set(key, m.Get(key))
	}
	return out
}
