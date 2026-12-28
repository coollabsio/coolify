package databases

import (
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
)

// PortTaken is isPublicPortAlreadyUsed(): whether another public database on the server has the port. It also counts the
// databases of services, and those that the user cannot see. except is the changed database, or nil.
func PortTaken(u *apiwrite.Unit, server int64, value any, except *apiwrite.Record) (bool, error) {
	port, err := strconv.ParseFloat(strings.TrimSpace(apiwrite.String(value)), 64)
	if err != nil {
		return false, errors.New("the public port is not a number")
	}
	parts := []string{`SELECT 'service_database'::text AS kind, id FROM service_databases WHERE deleted_at IS NULL AND is_public AND public_port=$2
 AND service_id IN (SELECT id FROM services WHERE server_id=$1 AND deleted_at IS NULL)`}
	for _, e := range Engines {
		if !e.Public() {
			continue
		}
		part := `SELECT '` + e.kind() + `', id FROM ` + apiwrite.ModelOf(e.kind()).Table + ` WHERE deleted_at IS NULL AND is_public AND public_port=$2 AND (
 destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1))`
		if e.Name == "postgresql" {
			part += " AND id<>0"
		}
		parts = append(parts, part)
	}
	kind, id := "", int64(0)
	if except != nil {
		kind, id = except.Model.Type, except.ID()
	}
	return u.Exists("("+strings.Join(parts, " UNION ALL ")+") d WHERE NOT (d.kind=$3 AND d.id=$4)", server, int64(port), kind, id)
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
