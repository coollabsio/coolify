package certs

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

const (
	directory = "/data/coolify/ssl"
	// CAFile is the CA certificate on each server. Containers mount it.
	CAFile = directory + "/coolify-ca.crt"

	databaseDays, caDays = 365, 3650
)

// CACommands is caCertificateFileCommands(). They write the file in place, because containers mount it.
func CACommands(certificate string) []string {
	return []string{
		"mkdir -p " + directory, "chown 9999:root " + directory, "chmod 700 " + directory,
		"find " + directory + " -mindepth 1 -maxdepth 1 -name coolify-ca.crt -type d -exec rm -rf {} +",
		"echo '" + base64.StdEncoding.EncodeToString([]byte(certificate)) + "' | base64 -d | tee " + CAFile + " > /dev/null",
		"chmod 644 " + CAFile,
	}
}

func storedCA(u *apiwrite.Unit, server int64) (*Pair, error) {
	rows, err := models.List[models.SslCertificate](u.Ctx, "id", "server_id=$1 AND is_ca_certificate", server)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &Pair{rows[0].SSLCertificate.Text(u.Crypt), rows[0].SSLPrivateKey.Text(u.Crypt)}, nil
}

// EnsureCA is $server->ensureCaCertificate(). It makes a missing CA certificate, writes it to the server and queues new
// certificates for the databases of the server.
func EnsureCA(ctx context.Context, env *serverstate.Env, server *remote.Server) (*Pair, error) {
	var ca *Pair
	created := false
	err := env.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if ca, err = storedCA(u, server.ID); err != nil || ca != nil {
			return err
		}
		if ca, err = generate("Coolify CA Certificate", nil, caDays, nil); err != nil {
			return failed(err)
		}
		created = true
		return store(u, ca, server.ID, caDays, apiwrite.M("is_ca_certificate", true, "common_name", "Coolify CA Certificate", "subject_alternative_names", []any{}))
	})
	if err != nil || !created {
		return ca, err
	}
	if _, err := env.Remote.Run(ctx, server, CACommands(ca.Certificate), remote.Opts{IgnoreErrors: true}); err != nil {
		return nil, err
	}
	return ca, env.Push(ctx, `App\Jobs\RegenerateSslCertJob`, handoff.Args{"server_id": server.ID, "force_regeneration": true})
}

func failed(err error) error { return fmt.Errorf("SSL Certificate generation failed: %w", err) }

func store(u *apiwrite.Unit, pair *Pair, server int64, days int, fields *apiwrite.Map) error {
	// A delete by query, as in PHP.
	if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM ssl_certificates WHERE resource_type IS NOT DISTINCT FROM $1 AND resource_id IS NOT DISTINCT FROM $2 AND server_id=$3",
		fields.Get("resource_type"), fields.Get("resource_id"), server); err != nil {
		return err
	}
	fields.Set("ssl_certificate", pair.Certificate)
	fields.Set("ssl_private_key", pair.Key)
	fields.Set("server_id", server)
	fields.Set("valid_until", u.Now().AddDate(0, 0, days).Format(time.DateTime))
	_, err := models.Create[models.SslCertificate](u.Ctx, fields)
	return err
}

// ErrScheduled stops the removal of a file with a backup schedule. The changes before it stay, as in PHP.
var ErrScheduled = errors.New("Delete this directory backup schedule and its archives before deleting the directory.")

var errGone = errors.New("the database is deleted")

func blank(text string) bool { return text == "" || text == "0" }

// Database is a database that gets a certificate.
type Database struct {
	Class     string // App\Models\StandaloneRedis
	ID        int64
	UUID      string
	Directory string   // Its directory on the server.
	Mount     string   // The directory of the certificate in the container.
	PEM       bool     // One server.pem with the certificate and the key.
	Name      string   // The common name of the certificate. The default is the UUID.
	Names     []string // More subject alternative names.

	gone bool // The certificate is left from a deleted database.
}

// Has tells if the database has a certificate.
func (d Database) Has(u *apiwrite.Unit) (bool, error) {
	return models.Exists[models.SslCertificate](u.Ctx, "resource_type=$1 AND resource_id=$2", d.Class, d.ID)
}

// Create is generateSslCertificate() for a database: it stores a certificate for the UUID and the address of the
// server, and the files that the container mounts. A new file also queues ServerStorageSaveJob.
func (d Database) Create(u *apiwrite.Unit, server *remote.Server, ca *Pair) error {
	address, err := address(u, server)
	if err != nil {
		return failed(err)
	}
	common := cmp.Or(d.Name, d.UUID)
	names := append([]string{"DNS:" + common}, d.Names...)
	if address != "" && address != "0" {
		names = append(names, serverName(address))
	}
	names = uniqueNames(names...)
	pair, err := generate(common, names, databaseDays, ca)
	if err != nil {
		return failed(err)
	}
	list := make([]any, len(names))
	for i, name := range names {
		list[i] = name
	}
	if err := store(u, pair, server.ID, databaseDays, apiwrite.M("resource_type", d.Class, "resource_id", d.ID, "configuration_dir", d.Directory,
		"mount_path", d.Mount, "is_ca_certificate", false, "common_name", common, "subject_alternative_names", list)); err != nil {
		return failed(err)
	}
	if blank(d.Directory) || blank(d.Mount) || blank(d.Class) || d.ID == 0 {
		return nil
	}
	if d.gone {
		return failed(errGone)
	}
	if err := d.removeFiles(u, "server.crt", "server.key", "server.pem"); err != nil {
		return failed(err)
	}
	files := [][3]string{{"server.crt", pair.Certificate, "644"}, {"server.key", pair.Key, "600"}}
	if d.PEM {
		files = [][3]string{{"server.pem", pair.Certificate + "\n" + pair.Key, "600"}}
	}
	for _, file := range files {
		if err := d.createFile(u, file[0], file[1], file[2]); err != nil {
			return failed(err)
		}
	}
	return nil
}

func (d Database) createFile(u *apiwrite.Unit, name, content, mode string) error {
	file := u.New("local_file_volume")
	path := d.Directory + "/ssl/" + name
	hash := sha256.Sum256([]byte(path))
	file.SetRaw("fs_path", path)
	file.SetRaw("fs_path_hash", hex.EncodeToString(hash[:]))
	if err := file.Fill(apiwrite.M("mount_path", d.Mount+"/"+name, "content", content, "is_directory", false, "resource_type", d.Class, "resource_id", d.ID)); err != nil {
		return err
	}
	file.SetRaw("chmod", mode)
	if err := u.SaveWithoutHooks(file); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\ServerStorageSaveJob`, Args: handoff.Args{"localFileVolume": handoff.Model("LocalFileVolume", file.ID())}})
	return nil
}

// Remove deletes the certificates of the database and the mounts of the certificate and the key.
func (d Database) Remove(u *apiwrite.Unit) error {
	if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM ssl_certificates WHERE resource_type=$1 AND resource_id=$2", d.Class, d.ID); err != nil {
		return err
	}
	if d.PEM {
		return d.removeFiles(u, "server.pem")
	}
	return d.removeFiles(u, "server.crt", "server.key")
}

func (d Database) removeFiles(u *apiwrite.Unit, names ...string) error {
	files, err := u.List("local_file_volume", "id", "resource_type=$1 AND resource_id=$2", d.Class, d.ID)
	if err != nil {
		return err
	}
	for i := range names {
		names[i] = d.Mount + "/" + names[i]
	}
	for _, file := range files {
		if !slices.Contains(names, file.Text("mount_path")) {
			continue
		}
		scheduled, err := models.Exists[models.ScheduledVolumeBackup](u.Ctx, "backupable_type=$1 AND backupable_id=$2", file.Model.Class, file.ID())
		if err != nil {
			return err
		}
		if scheduled {
			return ErrScheduled
		}
		if err := u.DeleteWithoutEvents(file); err != nil {
			return err
		}
	}
	return nil
}

// address is $server->getIp.
func address(u *apiwrite.Unit, server *remote.Server) (string, error) {
	if dockerconf.Dev() {
		return "127.0.0.1", nil
	}
	if server.IP != "host.docker.internal" && server.ID != 0 {
		return server.IP, nil
	}
	settings, err := models.Find[models.InstanceSettings](u.Ctx, 0)
	if err != nil {
		return "", err
	}
	if settings != nil {
		for _, address := range []*string{settings.PublicIPv4, settings.PublicIPv6} {
			if text := phpvalue.OrEmpty(address); apiwrite.Bool(text) {
				return text, nil
			}
		}
	}
	return "localhost", nil
}
