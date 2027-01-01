package operator

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/nodeadmin"
	"app/models"
	"go.laravel.com/crypt"
)

func init() {
	add(Command{Name: "app-key:reencrypt", Input: "{--dry-run : Count the values that use an old key without changing them} {--force : Re-encrypt without asking for confirmation}",
		Help: "Re-encrypt stored secrets with the current APP_KEY after a key rotation (old keys in APP_PREVIOUS_KEYS)", Run: reencrypt})
}

// accessorEncrypted are the columns that a model encrypts without a cast.
var accessorEncrypted = map[string][]string{
	"gitlab_app": {"webhook_token"}, "oauth_setting": {"client_secret"}, "user": {"two_factor_secret", "two_factor_recovery_codes"},
}

type encryptedColumn struct{ class, table, column string }

func encryptedColumns() (out []encryptedColumn) {
	for _, m := range apiwrite.Models() {
		columns := slices.Clone(accessorEncrypted[m.Type])
		for column, cast := range m.Casts {
			if strings.Contains(strings.ToLower(cast), "encrypted") && !slices.Contains(columns, column) {
				columns = append(columns, column)
			}
		}
		slices.Sort(columns)
		for _, column := range columns {
			out = append(out, encryptedColumn{m.Class[strings.LastIndex(m.Class, `\`)+1:], m.Table, column})
		}
	}
	return out
}

func reencrypt(c *Console) error {
	dryRun := c.Flag("dry-run")
	key := c.Key.Keys()[0]
	current, err := crypt.New("base64:"+base64.StdEncoding.EncodeToString(key), c.Key.Cipher())
	if err != nil {
		return err
	}
	if len(c.Key.Keys()) == 1 {
		c.Line("APP_PREVIOUS_KEYS is empty. Values encrypted with an old key cannot be decrypted.")
	}
	if !dryRun && !c.Flag("force") {
		if yes, err := c.Confirm("Re-encrypt all stored secrets with the current APP_KEY?", false); err != nil || !yes {
			return cmpErr(err, Failed)
		}
	}
	var table [][]string
	changed, failed := 0, 0
	for _, column := range encryptedColumns() {
		done, lost, err := c.reencryptColumn(current, column, dryRun)
		if err != nil {
			return err
		}
		changed, failed = changed+done, failed+lost
		if done+lost > 0 {
			table = append(table, []string{column.class, column.column, strconv.Itoa(done), strconv.Itoa(lost)})
		}
	}
	tokens, err := c.regenerateSentinelTokens(current, dryRun)
	if err != nil {
		return err
	}
	nodes, nodesFailed, err := c.rotateNodeTokens(current, dryRun)
	if err != nil {
		return err
	}
	tokens += nodes
	if len(table) > 0 {
		title := "Re-encrypted"
		if dryRun {
			title = "Uses an old key"
		}
		c.Table([]string{"Model", "Column", title, "Undecryptable"}, table)
	}
	if dryRun {
		c.Line("%d values and %d Sentinel tokens use an old key. Nothing was changed.", changed, tokens)
	} else {
		c.Line("Re-encrypted %d values.", changed)
		c.Line("Regenerated %d Sentinel tokens. Sentinel restarts on the servers where it is enabled.", tokens)
	}
	if nodesFailed > 0 {
		c.Line("%d Sentinel tokens of cluster servers could not be rotated. Rotate them on the server page before you remove APP_PREVIOUS_KEYS.", nodesFailed)
	}
	if failed > 0 {
		return c.Fail("%d values cannot be decrypted with APP_KEY or APP_PREVIOUS_KEYS. Do not remove APP_PREVIOUS_KEYS until you fix them.", failed)
	}
	if nodesFailed > 0 {
		return Failed
	}
	if !dryRun {
		c.Line("You can remove APP_PREVIOUS_KEYS when queued jobs finished. Sessions, invitation links, and old backups still need the previous key.")
	}
	return nil
}

// reencryptColumn keeps the format of a value: it encrypts the decrypted text again, which can be serialized or plain. It
// leaves text that was never encrypted.
func (c *Console) reencryptColumn(current *crypt.Encrypter, column encryptedColumn, dryRun bool) (changed, failed int, err error) {
	var exists bool
	if err := c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name=$2)`,
		column.table, column.column).Scan(&exists); err != nil || !exists {
		return 0, 0, err
	}
	type value struct {
		id   int64
		text string
	}
	last, first := int64(0), true
	for {
		rows, err := c.DB.QueryContext(c, `SELECT id,`+column.column+`::text FROM `+column.table+` WHERE `+column.column+` IS NOT NULL AND ($1 OR id>$2) ORDER BY id LIMIT 500`, first, last)
		if err != nil {
			return changed, failed, err
		}
		var page []value
		for rows.Next() {
			var v value
			if err = rows.Scan(&v.id, &v.text); err != nil {
				break
			}
			page = append(page, v)
		}
		rows.Close()
		if err := cmpErr(err, rows.Err()); err != nil {
			return changed, failed, err
		}
		for _, v := range page {
			if !usesOldKey(current, v.text) {
				continue
			}
			text, err := c.Key.DecryptString(v.text)
			if err != nil {
				failed++
				continue
			}
			if !dryRun {
				// The old value in the condition keeps a value that was saved during the run.
				if _, err := c.DB.ExecContext(c, `UPDATE `+column.table+` SET `+column.column+`=$3 WHERE id=$1 AND `+column.column+`::text=$2`, v.id, v.text, c.Key.EncryptString(text)); err != nil {
					return changed, failed, err
				}
			}
			changed++
		}
		if len(page) < 500 {
			return changed, failed, nil
		}
		last, first = page[len(page)-1].id, false
	}
}

// regenerateSentinelTokens replaces the tokens that are encrypted text themselves. Saving one restarts Sentinel with it.
func (c *Console) regenerateSentinelTokens(current *crypt.Encrypter, dryRun bool) (count int, err error) {
	ids, err := c.serverIDs()
	for _, id := range ids {
		if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
			settings, err := u.ServerSettings(id)
			if err != nil || settings == nil || !usesOldKey(current, settings.Text("sentinel_token")) {
				return err
			}
			count++
			if dryRun {
				return nil
			}
			server, err := u.Load("server", "id=$1", id)
			if err != nil || server == nil {
				return err
			}
			if err := u.GenerateSentinelToken(settings, server); err != nil {
				return err
			}
			return u.Save(settings)
		}); err != nil {
			return count, err
		}
	}
	return count, err
}

// rotateNodeTokens installs Sentinel again on each cluster server whose token is encrypted text of an old key.
func (c *Console) rotateNodeTokens(current *crypt.Encrypter, dryRun bool) (count, failed int, err error) {
	nodes, err := models.List[models.Node](c.Write.Context(c), "id", "sentinel_token IS NOT NULL")
	for _, node := range nodes {
		token, err := node.SentinelToken.Open(c.Key)
		if err != nil || !usesOldKey(current, token) {
			continue // The table already has a value that no key can decrypt.
		}
		if !dryRun {
			if err := nodeadmin.RotateToken(c, c.Write, node); err != nil {
				failed++
				c.Line("Could not rotate the Sentinel token of %s: %v", node.Name, err)
				continue
			}
		}
		count++
	}
	return count, failed, err
}

// usesOldKey tells whether the text is encrypted, but not with the current key.
func usesOldKey(current *crypt.Encrypter, text string) bool {
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return false
	}
	var payload struct{ IV, Value, Mac *string }
	if json.Unmarshal(raw, &payload) != nil || payload.IV == nil || payload.Value == nil || payload.Mac == nil {
		return false
	}
	_, err = current.DecryptString(text)
	return err != nil
}
