// Package backupstorage copies backup files between a server and an S3, SFTP, FTPS or WebDAV storage, and deletes them.
// It ports the parts of App\Models\S3Storage that backups need.
package backupstorage

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/storageprobe"
	"app/models"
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

	// The login of an SFTP storage. Without a private key, it logs in with the password in Secret.
	privateKey, hostKey string
	keyError            error
}

// IsS3 is false for an SFTP, FTPS or WebDAV storage.
func (s *Storage) IsS3() bool { return s.Type == "s3" }

// Load reads the storages with a condition, for example "id = $1". The caller checks the team.
func Load(ctx context.Context, d *live.Deps, order, where sqltext.SQL, args ...any) (list []*Storage, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := models.List[models.S3Storage](u.Ctx, order, where, args...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			key, keyErr := row.Key.Open(u.Crypt)
			secret, secretErr := row.Secret.Open(u.Crypt)
			s := &Storage{ID: row.ID, Name: row.Name, Type: row.Type, team: row.TeamID, Unreadable: keyErr != nil || secretErr != nil}
			s.Storage = outbound.Storage{UUID: row.UUID, Endpoint: phpvalue.OrEmpty(row.Endpoint), Region: row.Region, Bucket: phpvalue.OrEmpty(row.Bucket), Key: key, Secret: secret,
				PathStyle: row.UsePathStyleEndpoint, SkipTLSVerify: row.SkipTLSVerification}
			if s.Type == "sftp" {
				if err := s.loadLogin(u, row); err != nil {
					return err
				}
			}
			list = append(list, s)
		}
		return nil
	})
	return list, err
}

// loadLogin is sftpPrivateKey().
func (s *Storage) loadLogin(u *apiwrite.Unit, row *models.S3Storage) error {
	s.hostKey = phpvalue.OrEmpty(row.SftpHostKey)
	if row.PrivateKeyID == nil {
		return nil
	}
	key, err := models.LoadOwned[models.PrivateKey](u.Ctx, s.team, "id=$2 AND NOT is_git_related", *row.PrivateKeyID)
	if err != nil {
		return err
	}
	if key != nil {
		s.privateKey = key.PrivateKey.Text(u.Crypt)
	}
	if s.privateKey == "" {
		s.keyError = errors.New("The private key of this storage does not exist, belongs to another team, or is a Git deploy key.")
	}
	return nil
}

// Files opens an SFTP, FTPS or WebDAV storage. Close it.
func (s *Storage) Files(ctx context.Context, d *live.Deps) (*storageprobe.Files, error) {
	if s.Unreadable {
		return nil, errors.New("The payload is invalid.")
	}
	if s.keyError != nil {
		return nil, s.keyError
	}
	return storageprobe.Open(ctx, d.HTTP, storageprobe.Storage{Storage: s.Storage, Type: s.Type, PrivateKey: s.privateKey, HostKey: s.hostKey})
}

// Test is testConnection(shouldSave: true): it saves whether the storage is usable and which URL style works. The team gets
// one email when the storage stops working.
func (s *Storage) Test(ctx context.Context, d *live.Deps) error {
	if s.Unreadable {
		return errors.New("The payload is invalid.")
	}
	message := ""
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Load[models.S3Storage](u.Ctx, "id=$1", s.ID)
		if err != nil {
			return err
		}
		if row == nil {
			return errors.New("The selected backup storage no longer exists.")
		}
		if message, err = storageprobe.Test(u, d, notify.AppURL()+"/settings/advanced", row, false); err != nil {
			return err
		}
		s.PathStyle = row.UsePathStyleEndpoint
		return nil
	}); err != nil {
		return err
	}
	if message != "" {
		return errors.New(message)
	}
	return nil
}
