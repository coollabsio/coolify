package credentials

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/sshkeys"
	"app/models"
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
	if message := sshkeys.ValidationError(private); message != "" {
		return nil, apiwrite.FailMessage(422, message)
	}
	fingerprint := sshkeys.Fingerprint(private)
	taken, err := c.KeyExists(fingerprint, c.P.TeamID, nil)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, apiwrite.FailMessage(422, "Private key already exists.")
	}
	key, err := models.Create[models.PrivateKey](c.Ctx, apiwrite.M("team_id", c.P.TeamID, "name", name, "description", description, "private_key", private))
	if err != nil {
		return nil, err
	}
	context := keyContext(c, key)
	context.Set("fingerprint", fingerprint)
	if err := c.Audit("api.private_key.created", context); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", key.UUID))
}

func keyContext(c *apiwrite.Call, key *models.PrivateKey) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "private_key_uuid", key.UUID, "private_key_name", key.Name)
}

// findKey loads a key of the token team. Only an admin of the root team can
// change its keys, and the token team is then the root team.
func findKey(c *apiwrite.Call, uuid string) (*models.PrivateKey, error) {
	key, err := models.LoadOwned[models.PrivateKey](c.Ctx, c.P.TeamID, "uuid=$2", uuid)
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
	changes := apiwrite.OnlyInOrder(in, fields)
	if err := models.Update(c.Ctx, key, changes.Map); err != nil {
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
	return apiwrite.JSON(201, apiwrite.M("uuid", key.UUID))
}

// DeleteKey is SecurityController::delete_key().
func DeleteKey(c *apiwrite.Call) (*apiwrite.Response, error) {
	key, err := findKey(c, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	used, err := c.KeyInUse(key.ID, -1)
	if err != nil {
		return nil, err
	}
	if used {
		return apiwrite.JSON(422, apiwrite.M("message", "Private Key is in use and cannot be deleted.",
			"details", "This private key is currently being used by servers, applications, or Git integrations."))
	}
	if err := models.ForceDelete(c.Ctx, key); err != nil {
		return nil, err
	}
	if err := c.Audit("api.private_key.deleted", keyContext(c, key)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Private Key deleted.")
}

func ListKeys(c *api.Context) {
	items, err := keys(c, "")
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, items)
}

func ShowKey(c *api.Context) {
	items, err := keys(c, c.R.PathValue("uuid"))
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	if len(items) == 0 {
		apipage.Message(c.W, 404, "Private Key not found.")
		return
	}
	// A key of the root team can open the Coolify host.
	if c.P.TeamID == 0 && !c.P.Admin {
		c.Deny()
		return
	}
	apipage.Write(c.W, 200, items[0])
}

// keys reads the private keys of the team, or the one with the uuid. It
// decrypts each key to derive its public part. Only a token of an admin
// with read:sensitive receives the private key itself.
func keys(c *api.Context, uuid string) ([]map[string]any, error) {
	rows, err := c.DB.QueryContext(c.R.Context(), `
        SELECT k.private_key,jsonb_build_object('id',k.id,'uuid',k.uuid,'name',k.name,'description',k.description,
            'is_git_related',k.is_git_related,'team_id',k.team_id,'fingerprint',k.fingerprint,
            'created_at',to_char(k.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
            'updated_at',to_char(k.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
        FROM private_keys k WHERE k.team_id=$1 AND ($2='' OR k.uuid=$2) ORDER BY k.id`, c.P.TeamID, uuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reader, err := cryptreader.New()
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for rows.Next() {
		var encrypted string
		var raw []byte
		var item map[string]any
		if err := rows.Scan(&encrypted, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		private, err := cryptreader.String(reader, encrypted)
		if err != nil {
			return nil, err
		}
		key := sshkeys.Inspect(private)
		item["public_key"], item["key_type"], item["key_bits"], item["is_weak"] = key.Public, key.Kind, key.Bits, key.Weak
		if c.P.Sensitive {
			item["private_key"] = private
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
