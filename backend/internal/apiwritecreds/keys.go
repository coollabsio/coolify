package apiwritecreds

import (
	"encoding/base64"
	"errors"
	"strings"

	"app/internal/apikeys"
	"app/internal/apiwrite"
)

func keyRules(private string) []apiwrite.FieldRules {
	return []apiwrite.FieldRules{
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("private_key", private),
	}
}

func keyMessages() apiwrite.Messages {
	return apiwrite.APIMessages(apiwrite.MessagesOf("combinedMessages()"))
}

// decodeKey accepts a key that is not PEM text in base64. Other text stays as it is.
func decodeKey(text string) string {
	if strings.HasPrefix(text, "-----BEGIN") {
		return text
	}
	packed := strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "").Replace(text)
	encoding := base64.RawStdEncoding
	if strings.HasSuffix(packed, "=") {
		encoding = base64.StdEncoding
	}
	if raw, err := encoding.DecodeString(packed); err == nil {
		return string(raw)
	}
	return text
}

// CreateKey is SecurityController::create_key(). It ignores unknown fields.
func CreateKey(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(keyMessages(), keyRules("required|string")...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	name := in.Get("name")
	if !apiwrite.Bool(name) {
		if name, err = apiwrite.RandomName(); err != nil {
			return nil, err
		}
	}
	description := in.Get("description")
	if !in.Filled("description") {
		description = "Created by Coolify via API"
	}
	private := decodeKey(in.Text("private_key"))
	if message := apikeys.ValidationError(private); message != "" {
		return nil, apiwrite.FailMessage(422, message)
	}
	fingerprint := apikeys.Fingerprint(private)
	taken, err := c.KeyExists(fingerprint, c.P.TeamID, nil)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, apiwrite.FailMessage(422, "Private key already exists.")
	}
	key, err := c.Create("private_key", apiwrite.M("team_id", c.P.TeamID, "name", name, "description", description, "private_key", private))
	if err != nil {
		return nil, err
	}
	context := keyContext(c, key)
	context.Set("fingerprint", fingerprint)
	if err := c.Audit("api.private_key.created", context); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", key.UUID()))
}

func keyContext(c *apiwrite.Call, key *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "private_key_uuid", key.UUID(), "private_key_name", key.Get("name"))
}

// findKey loads a key of the token team. Only an admin of the root team can
// change its keys, and the token team is then the root team.
func findKey(c *apiwrite.Call, uuid string) (*apiwrite.Record, error) {
	key, err := c.Load("private_key", "team_id=$1 AND uuid=$2", c.P.TeamID, uuid)
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, apiwrite.NotFound("Private Key")
	}
	return key, c.AuthorizeAdmin("")
}

// UpdateKey is SecurityController::update_key().
func UpdateKey(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	fields := []string{"name", "description", "private_key"}
	if errs := in.Validate(keyMessages(), keyRules("string")...).Extra(in, fields...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	key, err := findKey(c, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	changes := only(in, fields)
	if err := key.Fill(changes.Map); err != nil {
		return nil, err
	}
	if err := c.Save(key); err != nil {
		var invalid *apiwrite.ValidationError
		if errors.As(err, &invalid) {
			return nil, invalid.Unwrap()
		}
		return nil, err
	}
	context := keyContext(c, key)
	context.Set("changed_fields", changes.Keys())
	if err := c.Audit("api.private_key.updated", context); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", key.UUID()))
}

// DeleteKey is SecurityController::delete_key(). It reads $request->uuid: a
// field of that name wins over the route.
func DeleteKey(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	var uuid any = c.Param("uuid")
	if in.Has("uuid") {
		uuid = in.Get("uuid")
	}
	if !apiwrite.Bool(uuid) {
		return apiwrite.Message(422, "UUID is required.")
	}
	key, err := findKey(c, apiwrite.String(uuid))
	if err != nil {
		return nil, err
	}
	used, err := c.KeyInUse(key.ID(), -1)
	if err != nil {
		return nil, err
	}
	if used {
		return apiwrite.JSON(422, apiwrite.M("message", "Private Key is in use and cannot be deleted.",
			"details", "This private key is currently being used by servers, applications, or Git integrations."))
	}
	if err := c.ForceDelete(key); err != nil {
		return nil, err
	}
	if err := c.Audit("api.private_key.deleted", keyContext(c, key)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Private Key deleted.")
}
