package databases

import (
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

// PortTaken is isPublicPortAlreadyUsed(): whether another public database on the server has the port. It also counts the
// databases of services, and those that the user cannot see. except is the changed database, or nil.
func PortTaken(u *apiwrite.Unit, server int64, value any, except *apiwrite.Record) (bool, error) {
	port, err := strconv.ParseFloat(strings.TrimSpace(apiwrite.String(value)), 64)
	if err != nil {
		return false, errors.New("the public port is not a number")
	}
	parts := []sqltext.SQL{`SELECT 'service_database'::text AS kind, id FROM service_databases WHERE deleted_at IS NULL AND is_public AND public_port=$2
 AND service_id IN (SELECT id FROM services WHERE server_id=$1 AND deleted_at IS NULL)`}
	for _, e := range Engines {
		if !e.Public() {
			continue
		}
		part := `SELECT '` + e.kind() + `', id FROM ` + sqltext.Name(apiwrite.ModelOf(string(e.kind())).Table) + ` WHERE deleted_at IS NULL AND is_public AND public_port=$2 AND ` + apiwrite.OnServer
		if e.Name == "postgresql" {
			part += " AND id<>0"
		}
		parts = append(parts, part)
	}
	kind, id := "", int64(0)
	if except != nil {
		kind, id = except.Model.Type, except.ID()
	}
	return u.Exists("("+sqltext.Join(parts, " UNION ALL ")+") d WHERE NOT (d.kind=$3 AND d.id=$4)", server, int64(port), kind, id)
}

// CheckPublicPort is PortTaken with the reply of the API.
func CheckPublicPort(c *apiwrite.Call, server int64, port any, except *apiwrite.Record) error {
	taken, err := PortTaken(c.Unit, server, port, except)
	if err != nil {
		return err
	}
	if taken {
		return apiwrite.FailMessage(400, "Public port already used by another database.")
	}
	return nil
}

// PublicValueChanged tells whether the request changes the stored public_port or public_port_timeout.
func PublicValueChanged(in apiwrite.Input, record *apiwrite.Record, field string) bool {
	number := func(value any) any {
		if apiwrite.Blank(value) {
			return nil
		}
		return apiwrite.Int(value)
	}
	return in.Has(field) && number(record.Get(field)) != number(in.Get(field))
}

// ProxyForbidden is the reply to a token without the deploy ability that changes the public proxy of a database.
func ProxyForbidden(missing string, state bool) error {
	reason := "Changing the public port or timeout of a public database restarts its proxy on the server"
	if state {
		reason = "Making a database public or private starts or stops its proxy on the server"
	}
	return apiwrite.FailMessage(403, missing+". "+reason+", so it needs a token with the deploy permission.")
}
