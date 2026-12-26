package credentials

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/sshkeys"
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
	changes := apiwrite.OnlyInOrder(in, fields)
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

// DeleteKey is SecurityController::delete_key().
func DeleteKey(c *apiwrite.Call) (*apiwrite.Response, error) {
	key, err := findKey(c, c.Param("uuid"))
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

type Keys struct {
	DB      *sql.DB
	Effects *access.Effects
	Cloud   bool
}

// Serve decrypts each key to derive its public part. Only a token of an admin
// with read:sensitive receives the private key itself.
func (h Keys) Serve(w http.ResponseWriter, r *http.Request, p access.Principal) {
	uuid := r.PathValue("uuid")
	rows, err := h.DB.QueryContext(r.Context(), `
        SELECT k.private_key,jsonb_build_object('id',k.id,'uuid',k.uuid,'name',k.name,'description',k.description,
            'is_git_related',k.is_git_related,'team_id',k.team_id,'fingerprint',k.fingerprint,
            'created_at',to_char(k.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
            'updated_at',to_char(k.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
        FROM private_keys k WHERE k.team_id=$1 AND ($2='' OR k.uuid=$2) ORDER BY k.id`, p.TeamID, uuid)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	reader, err := cryptreader.New()
	if err != nil {
		failure(w)
		return
	}
	items := []map[string]any{}
	for rows.Next() {
		var encrypted string
		var raw []byte
		var item map[string]any
		if rows.Scan(&encrypted, &raw) != nil || json.Unmarshal(raw, &item) != nil {
			failure(w)
			return
		}
		private, err := cryptreader.String(reader, encrypted)
		if err != nil {
			failure(w)
			return
		}
		key := sshkeys.Inspect(private)
		item["public_key"], item["key_type"], item["key_bits"], item["is_weak"] = key.Public, key.Kind, key.Bits, key.Weak
		if p.Sensitive {
			item["private_key"] = private
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	if uuid == "" {
		respond(w, 200, items)
		return
	}
	if len(items) == 0 {
		respond(w, 404, map[string]string{"message": "Private Key not found."})
		return
	}
	// A key of the root team can open the Coolify host.
	if p.TeamID == 0 && !p.Admin {
		h.Effects.AuditPolicyDenied(r, h.DB, h.Cloud, &p)
		respond(w, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
		return
	}
	respond(w, 200, items[0])
}
