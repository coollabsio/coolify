package apiview

import (
	"database/sql"
	"encoding/json"
	"errors"

	"app/internal/cryptreader"
	"go.laravel.com/crypt"
)

type record map[string]json.RawMessage

// EncryptedRecords reads rows of two columns: the public fields as a JSON
// object, and a JSON object with the encrypted fields or NULL. It adds the
// decrypted fields to the public ones when reveal is true.
func EncryptedRecords(rows *sql.Rows, reveal bool) ([]record, error) {
	return encryptedRecords(rows, reveal, false)
}

// GiteaRecords is EncryptedRecords for Gitea sources. Their third column tells
// for each row whether to reveal, and they get the field is_connected.
func GiteaRecords(rows *sql.Rows, reveal bool) ([]record, error) {
	return encryptedRecords(rows, reveal, true)
}

func encryptedRecords(rows *sql.Rows, revealAll, giteaSource bool) ([]record, error) {
	items := []record{}
	var reader *crypt.Encrypter
	for rows.Next() {
		var fields, encrypted []byte
		var item record
		reveal := revealAll
		columns := []any{&fields, &encrypted}
		if giteaSource {
			columns = append(columns, &reveal)
		}
		if err := rows.Scan(columns...); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(fields, &item); err != nil {
			return nil, err
		}
		if encrypted != nil {
			if reader == nil {
				var err error
				if reader, err = cryptreader.New(); err != nil {
					return nil, err
				}
			}
			if err := addSensitive(reader, item, encrypted, giteaSource, reveal); err != nil {
				return nil, err
			}
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func addSensitive(reader *crypt.Encrypter, item record, encrypted []byte, giteaSource, reveal bool) error {
	var values map[string]*string
	if err := json.Unmarshal(encrypted, &values); err != nil {
		return err
	}
	for key, value := range values {
		if value != nil {
			text, err := reader.DecryptString(*value)
			if err == nil {
				*value = text
			} else if key != "webhook_token" || !errors.Is(err, crypt.ErrInvalidPayload) {
				// Only GitLab webhook tokens support legacy plaintext. A wrong
				// key or failed authentication must never expose ciphertext.
				return err
			}
		}
		if reveal {
			encoded, err := json.Marshal(value)
			if err != nil {
				return err
			}
			item[key] = encoded
		}
	}
	if giteaSource {
		present := func(v *string) bool { return v != nil && *v != "" && *v != "0" }
		connected := present(values["access_token"]) && present(values["refresh_token"])
		item["is_connected"], _ = json.Marshal(connected)
	}
	return nil
}
