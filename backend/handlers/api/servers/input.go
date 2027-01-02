package servers

import (
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/servers"
	"app/models"
)

const invalidHostKey = `The SSH host key must contain public key lines ("type base64") or known_hosts lines.`

func messages() apiwrite.Messages {
	all := apiwrite.Messages{}
	for _, call := range []string{"serverUsernameMessages()", "combinedMessages()"} {
		for key, message := range apiwrite.MessagesOf(call) {
			all[key] = message
		}
	}
	all["name.not_regex"] = "The name must not contain control characters such as new lines."
	all["server_timezone.timezone"] = "The server_timezone must be a valid timezone."
	return apiwrite.APIMessages(all)
}

// connectionRules are the rules that create and update share. The private key is optional on update.
func connectionRules(keyRule string) []apiwrite.FieldRules {
	ip := "string|required"
	port := "integer|nullable|between:1,65535"
	user := apiwrite.RulesOf("serverUsernameRules(required: false)")
	if keyRule == "nullable" {
		ip = "sometimes|required|string"
		port = "sometimes|required|integer|between:1,65535"
		user = append([]any{"sometimes"}, apiwrite.RulesOf("serverUsernameRules()")...)
	}
	return []apiwrite.FieldRules{
		// The server name goes into one-line config files on the server.
		apiwrite.F("name", append([]any{`not_regex:/[\x00-\x1F\x7F]/`}, apiwrite.RulesOf("nameRules(required: false, nullable: false)")...)...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("ip", ip, apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		apiwrite.F("port", port),
		apiwrite.F("private_key_uuid", "string|"+keyRule),
		apiwrite.F("user", user...),
		apiwrite.F("server_role", "string|nullable|in:deployment,build,both"),
		apiwrite.F("is_build_server", "boolean|nullable"),
		apiwrite.F("instant_validate", "boolean|nullable"),
		apiwrite.F("proxy_type", "string|nullable"),
	}
}

func roleConflict(in apiwrite.Input) error {
	if !in.Filled("is_build_server") || !in.Filled("server_role") || in.Boolean("is_build_server", false) == (in.Text("server_role") == "build") {
		return nil
	}
	return apiwrite.InvalidField("is_build_server", "is_build_server is deprecated and conflicts with server_role. Send only server_role.")
}

// hostKeyOf is the normalized ssh_host_key of the request, or an error in errs.
func hostKeyOf(in apiwrite.Input, errs *apiwrite.Errors) string {
	text, _ := in.Get("ssh_host_key").(string)
	key := remote.NormalizeHostKeys(text)
	if in.Filled("ssh_host_key") && key == "" && !errs.Has("ssh_host_key") {
		errs.Add("ssh_host_key", invalidHostKey)
	}
	return key
}

func setHostKey(c *apiwrite.Call, settings *models.ServerSetting, key string) error {
	return models.Update(c.Ctx, settings, apiwrite.M("ssh_host_key", key, "ssh_host_key_source", "manual", "ssh_host_key_trusted_at", c.Now()))
}

func privateKey(c *apiwrite.Call, uuid string) (*models.PrivateKey, error) {
	key, err := models.LoadOwned[models.PrivateKey](c.Ctx, c.P.TeamID, "uuid=$2", uuid)
	if err == nil && key == nil {
		err = apiwrite.NotFound("Private key")
	}
	return key, err
}

// keyUUID is $server->privateKey?->uuid. key is the private_key_id of the server.
func keyUUID(c *apiwrite.Call, key any) (string, error) {
	keys, err := models.List[models.PrivateKey](c.Ctx, "id", "id=$1", key)
	if err != nil || len(keys) == 0 {
		return "", err
	}
	return keys[0].UUID, nil
}

func endpointFree(c *apiwrite.Call, ip string, port int64, except *int64) error {
	used, err := servers.EndpointInUse(c.Unit, ip, port, except)
	if err == nil && used {
		err = apiwrite.FailMessage(400, "A server with this IP/Domain and SSH port is already in use.")
	}
	return err
}

// needsDeploy is deployAbilityForbiddenResponse().
func needsDeploy(c *apiwrite.Call, reason string) error {
	if c.P.HasAbility("deploy") {
		return nil
	}
	return apiwrite.FailMessage(403, "Missing required permissions: deploy. "+reason)
}

// updateSettings is $server->settings()->update([...]): one query without casts and model events.
func updateSettings(c *apiwrite.Call, server int64, changes *apiwrite.Map) error {
	return servers.UpdateSettingsQuietly(c.Unit, server, changes)
}

func startValidation(c *apiwrite.Call, server int64) {
	c.Dispatch(handoff.Job{Class: `App\Actions\Server\ValidateServer`, Args: handoff.Args{"server": handoff.Model("Server", server)}})
}
