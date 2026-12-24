package apiwriteconf

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/secretmanager"
)

const teamCredentialsMessage = "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."

// secretRequest is a request for one secret manager source of a resource.
type secretRequest struct {
	*apiwrite.Call
	resource *apiwrite.Resource
	name     string
	source   *secretmanager.Source // Nil when the resource has no source with the name.
}

func (r *secretRequest) read() error {
	in, err := r.All()
	if err != nil {
		return err
	}
	name := any(secretmanager.Default)
	if in.Has("name") {
		name = in.Get("name")
	}
	if !secretmanager.ValidSource(name) {
		return apiwrite.InvalidField("name", "Use a source name of lowercase letters, digits, - and _ (up to 63 characters), starting with a letter or digit.")
	}
	r.name = name.(string)
	r.source, err = secretmanager.Find(r.Unit, r.resource.Record, r.P.TeamID, r.name)
	return err
}

// secrets makes the handler of a route below /{kind}s/{uuid}/secret-manager.
func secrets(kind string, handle func(*secretRequest) (*apiwrite.Response, error)) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		resource, err := c.Find(kind, c.Param("uuid"))
		if err != nil {
			return nil, err
		}
		if err := c.Authorize("update", resource); err != nil {
			return nil, err
		}
		return handle(&secretRequest{Call: c, resource: resource})
	}
}

// sourceSecrets is for the routes that need an existing source.
func sourceSecrets(kind string, handle func(*secretRequest) (*apiwrite.Response, error)) apiwrite.Handler {
	return secrets(kind, func(r *secretRequest) (*apiwrite.Response, error) {
		if err := r.read(); err != nil {
			return nil, err
		}
		if r.source == nil {
			message := "The resource has no secret manager source."
			if r.name != secretmanager.Default {
				message = `The resource has no secret manager source named "` + r.name + `".`
			}
			return nil, apiwrite.FailMessage(404, message)
		}
		return handle(r)
	})
}

func (r *secretRequest) audit(action string, context ...any) error {
	kind := r.resource.Model.Type
	all := apiwrite.M("team_id", r.P.TeamID, kind+"_uuid", r.resource.UUID(), kind+"_name", r.resource.Get("name"), "source", r.name)
	for i := 0; i < len(context); i += 2 {
		all.Set(context[i].(string), context[i+1])
	}
	return r.Audit("api."+kind+".secret_manager."+action, all)
}

func fetchFailed(err error) error {
	return apiwrite.FailMessage(400, "Could not fetch keys: "+err.Error())
}

// SetSecretSource links a token as a source, or changes the source.
func SetSecretSource(kind string) apiwrite.Handler {
	return secrets(kind, func(r *secretRequest) (*apiwrite.Response, error) {
		in, err := r.JSONBody()
		if err != nil {
			return nil, err
		}
		if err := r.read(); err != nil {
			return nil, err
		}
		token, err := r.token(in.Get("integration_token_uuid"))
		if err != nil {
			return nil, err
		}
		if token == nil {
			return nil, apiwrite.FailMessage(404, "Secret manager integration token not found.")
		}
		rules := []apiwrite.FieldRules{apiwrite.F("name", "sometimes|string"), apiwrite.F("integration_token_uuid", "required|string"), apiwrite.F("settings", "sometimes|array")}
		rules = append(rules, settingRules(token)...)
		if errs := in.Validate(apiwrite.APIMessages(nil), rules...).Extra(in, "name", "integration_token_uuid", "settings"); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		if !r.P.Allows("write", "", "", "") {
			return nil, apiwrite.Denied(teamCredentialsMessage)
		}
		sent, _ := in.Get("settings").(*phpvalue.Map)
		settings := apiwrite.M()
		for _, rule := range rules {
			if key, ok := strings.CutPrefix(rule.Name, "settings."); ok && !apiwrite.Blank(sent.Get(key)) {
				settings.Set(key, sent.Get(key))
			}
		}
		attributes := apiwrite.M("integration_token_id", token.ID(), "settings", nil)
		if settings.Len() > 0 {
			attributes.Set("settings", settings)
		}
		link, err := r.saveSource(attributes)
		if err != nil {
			return nil, err
		}
		if err := r.audit("source_updated", "integration_token_uuid", token.UUID(), "provider", token.Get("provider")); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, apiwrite.M("name", r.name, "integration_token_uuid", token.UUID(), "provider", token.Get("provider"), "settings", link.Get("settings")))
	})
}

func (r *secretRequest) saveSource(attributes *apiwrite.Map) (*apiwrite.Record, error) {
	if r.source != nil {
		if err := r.source.Link.Fill(attributes); err != nil {
			return nil, err
		}
		return r.source.Link, r.Save(r.source.Link)
	}
	attributes.Set("name", r.name)
	attributes.Set("resourceable_type", r.resource.Model.Class)
	attributes.Set("resourceable_id", r.resource.ID())
	return r.Create("secret_manager_link", attributes)
}

// token gives a secret manager token of the team of the resource, or nil.
func (r *secretRequest) token(uuid any) (*apiwrite.Record, error) {
	text, ok := uuid.(string)
	if !ok {
		return nil, nil
	}
	tokens, err := r.List("integration_token", "id", "team_id=$1 AND uuid=$2 AND provider IN ('doppler','infisical','vault')", r.P.TeamID, text)
	if err != nil || len(tokens) == 0 {
		return nil, err
	}
	capabilities, _ := tokens[0].Get("capabilities").([]any)
	if !slices.Contains(capabilities, any("secrets")) {
		return nil, nil
	}
	return tokens[0], nil
}

func settingRules(token *apiwrite.Record) []apiwrite.FieldRules {
	required := func(names ...string) []apiwrite.FieldRules {
		var out []apiwrite.FieldRules
		for _, name := range names {
			out = append(out, apiwrite.F("settings."+name, "required|string"))
		}
		return out
	}
	switch token.Text("provider") {
	case "doppler":
		// Other Doppler tokens belong to one config.
		if strings.HasPrefix(token.Text("token"), "dp.sa.") {
			return required("project", "config")
		}
	case "infisical":
		return append(required("project_id", "environment"), apiwrite.F("settings.secret_path", "nullable|string"))
	case "vault":
		return required("mount", "path")
	}
	return nil
}

// RemoveSecretSource keeps the variables that reference the source.
func RemoveSecretSource(kind string) apiwrite.Handler {
	return sourceSecrets(kind, func(r *secretRequest) (*apiwrite.Response, error) {
		if err := r.Delete(r.source.Link); err != nil {
			return nil, err
		}
		if err := r.audit("source_removed", "integration_token_uuid", r.source.Token.UUID(), "provider", r.source.Token.Get("provider")); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Secret manager source removed. Existing references to it fail the next deployment until they are removed.")
	})
}

// SecretKeys lists the names of the secrets of a source.
func SecretKeys(kind string) apiwrite.Handler {
	return sourceSecrets(kind, func(r *secretRequest) (*apiwrite.Response, error) {
		found, err := r.source.Fetch(r.AdvancedSettingsURL())
		if err != nil {
			return nil, fetchFailed(err)
		}
		keys := secretmanager.Keys(found)
		if err := r.audit("keys_viewed", "key_count", len(keys)); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, apiwrite.M("keys", keys))
	})
}

var variableKey = apiwrite.PatternOf("ENVIRONMENT_VARIABLE_KEY_PATTERN")

// AddSecretReference creates a variable that reads one secret.
func AddSecretReference(kind string) apiwrite.Handler {
	return sourceSecrets(kind, func(r *secretRequest) (*apiwrite.Response, error) {
		in, err := r.JSONBody()
		if err != nil {
			return nil, err
		}
		if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("key", "required|string|max:255"), apiwrite.F("name", "sometimes|string")).Extra(in, "key", "name"); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		key := in.Text("key")
		found, err := r.source.Fetch(r.AdvancedSettingsURL())
		if err != nil {
			return nil, fetchFailed(err)
		}
		if _, ok := found[key]; !ok {
			return nil, apiwrite.InvalidField("key", key+" is not a key of the secret manager source.")
		}
		if !variableKey.Match(key) {
			return nil, apiwrite.InvalidField("key", key+" is not a valid variable name.")
		}
		owner, err := envvars.OwnerOf(r.Unit, r.resource.Record)
		if err != nil {
			return nil, err
		}
		if existing, err := owner.Find(key, false); err != nil {
			return nil, err
		} else if existing != nil {
			return nil, apiwrite.InvalidField("key", "A variable with the key "+key+" already exists.")
		}
		value := secretmanager.Reference(r.name, key)
		if _, err := owner.Create(apiwrite.M("key", key, "value", value)); err != nil {
			return nil, err
		}
		if err := r.audit("reference_created", "secret_key", key); err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, apiwrite.M("key", key, "value", value))
	})
}

// ImportSecrets creates a variable for each secret that has none.
func ImportSecrets(kind string) apiwrite.Handler {
	return sourceSecrets(kind, func(r *secretRequest) (*apiwrite.Response, error) {
		found, err := r.source.Fetch(r.AdvancedSettingsURL())
		if err != nil {
			return nil, fetchFailed(err)
		}
		owner, err := envvars.OwnerOf(r.Unit, r.resource.Record)
		if err != nil {
			return nil, err
		}
		variables, err := owner.List(false)
		if err != nil {
			return nil, err
		}
		existing := map[string]bool{}
		for _, variable := range variables {
			existing[variable.Text("key")] = true
		}
		imported, skipped := []string{}, []string{}
		for _, key := range secretmanager.Keys(found) {
			switch {
			case !variableKey.Match(key):
				skipped = append(skipped, key)
			case !existing[key]:
				if _, err := owner.Create(apiwrite.M("key", key, "value", secretmanager.Reference(r.name, key))); err != nil {
					return nil, err
				}
				imported = append(imported, key)
			}
		}
		if err := r.audit("references_imported", "key_count", len(imported), "secret_keys", imported, "skipped_key_count", len(skipped)); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, apiwrite.M("imported", imported, "skipped", skipped))
	})
}
