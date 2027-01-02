package storageprobe

import (
	"errors"
	"log"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
	"app/models"
)

// Test is S3Storage::testConnection(shouldSave: true). It returns the message for the user, or "". It commits the unit
// before slow work. settingsURL is route('settings.advanced'). Only a test that an admin started accepts and saves the
// host key of a new SFTP server.
func Test(u *apiwrite.Unit, d *live.Deps, settingsURL string, storage *models.S3Storage, acceptNewHostKey bool) (string, error) {
	record, err := models.Record(u.Ctx, storage)
	if err != nil {
		return "", err
	}
	message, err := test(u, d, settingsURL, record, acceptNewHostKey, true)
	if err != nil {
		return "", err
	}
	return message, u.Save(record)
}

// Check is S3Storage::testConnection(acceptNewHostKey: true) of a storage with values of a form. It changes only the
// record: is_usable, unusable_email_sent, the URL style and the host key. Like Test, it commits the unit.
func Check(u *apiwrite.Unit, d *live.Deps, settingsURL string, storage *apiwrite.Record) (string, error) {
	return test(u, d, settingsURL, storage, true, false)
}

func test(u *apiwrite.Unit, d *live.Deps, settingsURL string, storage *apiwrite.Record, acceptNewHostKey, stored bool) (string, error) {
	for _, field := range []string{"key", "secret"} {
		if storage.Raw(field) != nil && storage.Get(field) == nil {
			return "", errors.New("cannot decrypt the " + field + " of the storage")
		}
	}
	if err := u.Commit(); err != nil {
		return "", err
	}
	failure, err := probeStorage(u, settingsURL, storage, acceptNewHostKey, stored)
	if err == nil {
		// A worker that stops says nothing about the storage.
		err = u.Ctx.Err()
	}
	if err != nil {
		return "", err
	}
	result := apiwrite.M("unusable_email_sent", false, "is_usable", true)
	message := ""
	if failure != nil {
		message = Friendly(storage.Text("type"), failure)
		result = apiwrite.M("is_usable", false)
		if sent := storage.Get("unusable_email_sent"); sent != nil && !apiwrite.Bool(sent) && mailStorageError(u, d, storage, failure.Error()) {
			result.Set("unusable_email_sent", true)
		}
	}
	return message, storage.Fill(result)
}

// probeStorage returns the failure of the storage, and an error of Coolify itself.
func probeStorage(u *apiwrite.Unit, settingsURL string, storage *apiwrite.Record, acceptNewHostKey, stored bool) (failure, err error) {
	s := Storage{Type: storage.Text("type"), HostKey: storage.Text("sftp_host_key"), Storage: outbound.Storage{
		UUID: storage.UUID(), Endpoint: storage.Text("endpoint"), Region: storage.Text("region"), Bucket: storage.Text("bucket"), Key: storage.Text("key"), Secret: storage.Text("secret"),
		PathStyle: storage.Raw("use_path_style_endpoint") == nil || apiwrite.Bool(storage.Raw("use_path_style_endpoint")), SkipTLSVerify: apiwrite.Bool(storage.Raw("skip_tls_verification"))}}
	if s.Type == "s3" {
		pathStyle, failure := u.HTTP.ProbeStorage(u.Ctx, s.Storage, settingsURL)
		if pathStyle != s.PathStyle {
			return failure, storage.Set("use_path_style_endpoint", pathStyle)
		}
		return failure, nil
	}
	in := apiwrite.Input{Map: apiwrite.M("endpoint", storage.Get("endpoint"), "key", storage.Get("key"), "secret", storage.Get("secret"), "private_key_id", storage.Get("private_key_id"))}
	f := apiwrite.F
	rules := []apiwrite.FieldRules{EndpointRules(u, settingsURL, s, "required", storage.Get("endpoint")), f("key", "required", "string", "max:255", LoginName)}
	if s.Type == "sftp" {
		rules = append(rules, f("secret", "required_without:private_key_id", "nullable", "string", "max:255"),
			f("private_key_id", "nullable", "integer", PrivateKeyRule(u, "id", "private key id", apiwrite.Int(storage.Raw("team_id")))))
	} else {
		rules = append(rules, f("secret", "required", "string", "max:255"))
	}
	if errs := in.Validate(nil, rules...); errs.Any() {
		return errors.New("Storage settings are not allowed: " + errs.First()), nil
	}
	if s.Type == "sftp" && s.HostKey == "" && !acceptNewHostKey {
		return errors.New(HostKeyMissing), nil
	}
	if s.Type == "sftp" && storage.Raw("private_key_id") != nil {
		key, err := models.Lock[models.PrivateKey](u.Ctx, apiwrite.Int(storage.Raw("private_key_id")))
		if err != nil {
			return nil, err
		}
		s.PrivateKey = key.PrivateKey.Text(u.Crypt)
	}
	// The test can take a minute, so it must not keep the transaction open.
	if err := u.Commit(); err != nil {
		return nil, err
	}
	return Run(u.Ctx, u.HTTP, s, func(hostKey string) error {
		if hostKey == "" {
			return errors.New("The SFTP server did not present a host key.")
		}
		if !stored {
			storage.SetRaw("sftp_host_key", hostKey)
			return nil
		}
		saved, err := u.PinSFTPHostKey(storage, hostKey)
		if err != nil {
			return err
		}
		if !saved {
			return errors.New("The storage settings changed during the connection test. Validate the connection again.")
		}
		return u.Commit()
	}), nil
}

// mailStorageError tells the admins of the team, only when the instance can send email. Like PHP, it only logs a failure.
func mailStorageError(u *apiwrite.Unit, d *live.Deps, storage *apiwrite.Record, reason string) bool {
	settings, err := notify.Settings(u.Ctx, d)
	if err != nil || notify.Provider(settings.ResendEnabled, settings.SMTPEnabled) == "" {
		return false
	}
	failed := func() bool {
		log.Printf("cannot send the connection error of storage %s", storage.UUID())
		return false
	}
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT u.email FROM users u JOIN team_user m ON m.user_id=u.id WHERE m.team_id=$1 AND m.role IN ('admin','owner')", storage.Raw("team_id"))
	if err != nil {
		return failed()
	}
	defer rows.Close()
	var emails []string
	for rows.Next() {
		var email string
		if rows.Scan(&email) != nil {
			return failed()
		}
		emails = append(emails, email)
	}
	if rows.Err() != nil {
		return failed()
	}
	mail := notify.StorageError(storage.Text("name"), notify.BaseURL(settings)+"/storages/"+storage.UUID(), reason)
	for _, email := range emails {
		if notify.SendInstance(u.Ctx, d, settings, mail, true, email, "") != nil {
			return failed()
		}
	}
	return true
}
