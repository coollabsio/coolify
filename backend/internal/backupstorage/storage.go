// Package backupstorage sends backup files from a server to an S3 storage. It ports the parts of App\Models\S3Storage
// that backups need. Only PHP can use SFTP, FTPS and WebDAV storages, see IsS3.
package backupstorage

import (
	"cmp"
	"context"
	"errors"
	"log"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
)

// Storage is an s3_storages row.
type Storage struct {
	outbound.Storage
	ID   int64
	Name string
	Type string
	team int64
	// Unreadable is set when the keys cannot be decrypted.
	Unreadable bool
}

// IsS3 is false for a storage that only PHP can use.
func (s *Storage) IsS3() bool { return s.Type == "s3" }

// Load reads the storages with a condition, for example "id = $1". The caller checks the team.
func Load(ctx context.Context, d *live.Deps, order, where string, args ...any) (list []*Storage, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.List("s3_storage", order, where, args...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			s := &Storage{ID: row.ID(), Name: row.Text("name"), Type: row.Text("type"), team: apiwrite.Int(row.Raw("team_id"))}
			s.Storage = outbound.Storage{UUID: row.UUID(), Endpoint: row.Text("endpoint"), Region: row.Text("region"), Bucket: row.Text("bucket"), Key: row.Text("key"), Secret: row.Text("secret"),
				PathStyle: row.Raw("use_path_style_endpoint") == nil || apiwrite.Bool(row.Raw("use_path_style_endpoint")), SkipTLSVerify: apiwrite.Bool(row.Raw("skip_tls_verification"))}
			if row.Raw("key") != nil && row.Get("key") == nil || row.Raw("secret") != nil && row.Get("secret") == nil {
				s.Unreadable = true
			}
			list = append(list, s)
		}
		return nil
	})
	return list, err
}

// Test is testConnection(shouldSave: true): it lists the bucket, and saves whether the storage is usable and which URL
// style works. The team gets one email when the storage stops working.
func (s *Storage) Test(ctx context.Context, d *live.Deps) error {
	if s.Unreadable {
		return errors.New("The payload is invalid.")
	}
	pathStyle, failure := d.HTTP.TestStorage(ctx, s.Storage, notify.AppURL()+"/settings/advanced")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.PathStyle = pathStyle
	return errors.Join(failure, s.save(ctx, d, failure))
}

func (s *Storage) save(ctx context.Context, d *live.Deps, failure error) error {
	sent := failure == nil
	if failure != nil {
		tell := false
		if err := d.DB.QueryRowContext(ctx, "SELECT unusable_email_sent FROM s3_storages WHERE id = $1", s.ID).Scan(&tell); err == nil && !tell {
			if sent, err = s.mail(ctx, d, failure); err != nil {
				log.Printf("backupstorage: cannot send the connection error of storage %s", s.UUID)
			}
		}
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := u.Load("s3_storage", "id=$1", s.ID)
		if err != nil || row == nil {
			return err
		}
		values := apiwrite.M("is_usable", failure == nil)
		if sent {
			values.Set("unusable_email_sent", failure != nil)
		}
		if !s.PathStyle && (row.Raw("use_path_style_endpoint") == nil || apiwrite.Bool(row.Raw("use_path_style_endpoint"))) {
			values.Set("use_path_style_endpoint", false)
		}
		if err := row.Fill(values); err != nil {
			return err
		}
		return u.Save(row)
	})
}

// mail tells the admins of the team. It reports false when the instance sends no email.
func (s *Storage) mail(ctx context.Context, d *live.Deps, failure error) (bool, error) {
	settings, err := notify.InstanceSettings(ctx, d)
	if err != nil || notify.Provider(settings) == "" {
		return false, err
	}
	rows, err := d.DB.QueryContext(ctx, `SELECT u.email FROM team_user m JOIN users u ON u.id = m.user_id WHERE m.team_id = $1 AND m.role IN ('admin', 'owner') ORDER BY m.id`, s.team)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var emails []string
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return false, err
		}
		emails = append(emails, email)
	}
	if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
		return false, err
	}
	message := notify.StorageError(s.Name, notify.BaseURL(settings)+"/storages/"+s.UUID, failure.Error())
	for _, email := range emails {
		if err := notify.SendInstance(ctx, d, settings, message, true, email, ""); err != nil {
			return false, err
		}
	}
	return true, nil
}
