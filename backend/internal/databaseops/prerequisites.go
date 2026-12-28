package databaseops

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/dbstart/certs"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

const (
	clickhouseData = "/var/lib/clickhouse"
	missingCA      = "No CA certificate found for this database. Please generate a CA certificate for this server in the server/advanced page."
)

// ServerID is $database->destination->server_id.
func ServerID(u *apiwrite.Unit, database *apiwrite.Record) (id int64, err error) {
	table := "standalone_dockers"
	if strings.HasSuffix(apiwrite.String(database.Raw("destination_type")), `\SwarmDocker`) {
		table = "swarm_dockers"
	}
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT server_id FROM "+table+" WHERE id=$1", database.Raw("destination_id")).Scan(&id)
	return id, err
}

// PrerequisiteError is StartDatabase::prerequisiteError(): the reason why a
// start can only fail, or an empty text. It commits before it runs a command.
func PrerequisiteError(u *apiwrite.Unit, database *apiwrite.Record) (string, error) {
	if database.Model.Type == "standalone_clickhouse" {
		volume, err := AnonymousDataVolume(u, database)
		if err != nil {
			return "", err
		}
		if volume != "" {
			return "This ClickHouse database keeps its current data in the unnamed Docker volume " + volume + ", not in its data volume. A start or restart would use the data volume, and the current data would seem lost. On the database's General page, click \"Keep current data\" first.", nil
		}
	}
	if !apiwrite.Bool(database.Get("enable_ssl")) {
		return "", nil
	}
	server, err := ServerID(u, database)
	if err != nil {
		return "", err
	}
	found, err := models.Exists[models.SslCertificate](u.Ctx, "server_id=$1 AND is_ca_certificate", server)
	if err != nil || found {
		return "", err
	}
	host, err := serverstate.Load(u.Ctx, u.Tx, server)
	if err != nil {
		return "", err
	}
	if err := u.Commit(); err != nil {
		return "", err
	}
	ca, err := certs.EnsureCA(u.Ctx, &serverstate.Env{DB: u.DB, Remote: u.Remote, Queue: u.Queue, Write: u.Service, Now: u.Now}, host.Server)
	if err != nil {
		return "", err
	}
	if ca == nil {
		return missingCA, nil
	}
	return "", nil
}

// AnonymousDataVolume is StandaloneClickhouse::anonymousDataVolume(): the name
// of the unnamed volume that holds the data of the container, or an empty text.
func AnonymousDataVolume(u *apiwrite.Unit, database *apiwrite.Record) (string, error) {
	id, err := ServerID(u, database)
	if err != nil {
		return "", err
	}
	server, err := serverstate.Load(u.Ctx, u.Tx, id)
	if err != nil {
		return "", err
	}
	if !(&serverstate.Env{}).Functional(server) {
		return "", nil
	}
	if err := u.Commit(); err != nil {
		return "", err
	}
	const format = `{{range .Mounts}}{{if eq .Destination "` + clickhouseData + `"}}{{.Type}} {{.Name}}{{end}}{{end}}`
	out, err := u.Remote.Run(u.Ctx, server.Server, []string{
		"docker inspect --format " + remote.Quote(format) + " " + remote.Quote(database.UUID()) + " 2>/dev/null || true",
	}, remote.Opts{IgnoreErrors: true, Short: true})
	if err != nil {
		return "", nil // PHP ignores every failure of this command.
	}
	kind, name, _ := strings.Cut(strings.TrimSpace(out.Text), " ")
	if kind != "volume" || !apiwrite.PatternOf("VOLUME_NAME_PATTERN").Match(name) {
		return "", nil
	}
	known, err := models.Exists[models.LocalPersistentVolume](u.Ctx, "resource_type=$1 AND resource_id=$2 AND name=$3", database.Model.Class, database.ID(), name)
	if err != nil || known {
		return "", err
	}
	return name, nil
}
