package certs

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

const namespace = `App\Models\`

// databases are the models that can have a certificate.
var databases = []string{"StandalonePostgresql", "StandaloneMysql", "StandaloneMariadb", "StandaloneMongodb", "StandaloneRedis",
	"StandaloneKeydb", "StandaloneDragonfly", "StandaloneClickhouse", "StandaloneInfluxdb", "StandaloneSqlite"}

// Renew makes new certificates for the databases of one server, or of each server for nil. Without force it takes only the certificates that end in 14 days. It gives the databases with a new
// certificate. One failure does not stop the other certificates.
func Renew(ctx context.Context, env *serverstate.Env, server *int64, force bool) ([]handoff.ModelRef, error) {
	var stored []*models.SslCertificate
	err := env.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		stored, err = models.List[models.SslCertificate](u.Ctx, "id", "($1::bigint IS NULL OR server_id=$1) AND ($2 OR valid_until<=$3) AND server_id IS NOT NULL AND NOT is_ca_certificate",
			server, force, u.Now().AddDate(0, 0, 14).Format("2006-01-02 15:04:05"))
		return err
	})
	if err != nil {
		return nil, err
	}
	var renewed []handoff.ModelRef
	for _, certificate := range stored {
		found, err := renew(ctx, env, certificate)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			log.Printf("failed to regenerate SSL certificate %d: %v", certificate.ID, err)
		} else if found != nil {
			renewed = append(renewed, *found)
		}
	}
	return renewed, nil
}

var errNoCA = errors.New("the server has no CA certificate")

// renew keeps a new certificate also when its database is gone or its files cannot change, as in PHP.
func renew(ctx context.Context, env *serverstate.Env, certificate *models.SslCertificate) (renewed *handoff.ModelRef, err error) {
	var problem error
	err = env.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		id := *certificate.ServerID // The query leaves out the certificates of clusters, which have no server.
		server, err := remote.LoadServer(ctx, u.Tx, id)
		if errors.Is(err, remote.ErrServerNotFound) {
			return errNoCA
		}
		if err != nil {
			return err
		}
		ca, err := storedCA(u, id)
		if err != nil {
			return err
		}
		if ca == nil {
			return errNoCA
		}
		class := phpvalue.OrEmpty(certificate.ResourceType)
		owner := Database{Class: class, Name: certificate.CommonName,
			Directory: phpvalue.OrEmpty(certificate.ConfigurationDir), Mount: phpvalue.OrEmpty(certificate.MountPath), PEM: class == namespace+"StandaloneMongodb"}
		if certificate.ResourceID != nil {
			owner.ID = *certificate.ResourceID
		}
		names, _ := certificate.SubjectAlternativeNames.Decode().([]any)
		for _, name := range names {
			owner.Names = append(owner.Names, apiwrite.String(name))
		}
		name := strings.TrimPrefix(class, namespace)
		if slices.Contains(databases, name) {
			kind := "standalone_" + strings.ToLower(strings.TrimPrefix(name, "Standalone"))
			rows, err := u.List(kind, "id", "id=$1", owner.ID)
			if err != nil {
				return err
			}
			if owner.gone = len(rows) == 0; !owner.gone {
				ref := handoff.Model(name, owner.ID)
				renewed = &ref
			}
		} else {
			owner.gone = true
		}
		problem = owner.Create(u, server, ca)
		if errors.Is(problem, ErrScheduled) || errors.Is(problem, errGone) {
			return nil
		}
		return problem
	})
	if err == nil && problem != nil {
		err = fmt.Errorf("the certificate is new, but its files are not: %w", problem)
	}
	return renewed, err
}
