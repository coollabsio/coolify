// Package backupstorage sends backup files from a server to an S3 storage. It ports the parts of App\Models\S3Storage
// that backups need. Only PHP can use SFTP, FTPS and WebDAV storages, see IsS3.
package backupstorage

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/storageprobe"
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
				PathStyle: usesPathStyle(row), SkipTLSVerify: apiwrite.Bool(row.Raw("skip_tls_verification"))}
			if row.Raw("key") != nil && row.Get("key") == nil || row.Raw("secret") != nil && row.Get("secret") == nil {
				s.Unreadable = true
			}
			list = append(list, s)
		}
		return nil
	})
	return list, err
}

// Test is testConnection(shouldSave: true): it saves whether the storage is usable and which URL style works. The team gets
// one email when the storage stops working.
func (s *Storage) Test(ctx context.Context, d *live.Deps) error {
	if s.Unreadable {
		return errors.New("The payload is invalid.")
	}
	message := ""
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := u.Load("s3_storage", "id=$1", s.ID)
		if err != nil {
			return err
		}
		if row == nil {
			return errors.New("The selected backup storage no longer exists.")
		}
		if message, err = storageprobe.Test(u, d, notify.AppURL()+"/settings/advanced", row, false); err != nil {
			return err
		}
		s.PathStyle = usesPathStyle(row)
		return nil
	}); err != nil {
		return err
	}
	if message != "" {
		return errors.New(message)
	}
	return nil
}

func usesPathStyle(row *apiwrite.Record) bool {
	return row.Raw("use_path_style_endpoint") == nil || apiwrite.Bool(row.Raw("use_path_style_endpoint"))
}
