package databases

import (
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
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

// ProxyChange separates the permission to edit public access from the job to run now.
type ProxyChange struct {
	Port           any
	CheckPort      bool
	start, stop    bool
	requiresDeploy bool
	stateChanged   bool
	stopped        bool
}

// ProxyUpdate computes the effective port even when the request only toggles public access.
func ProxyUpdate(in apiwrite.Input, record *apiwrite.Record) ProxyChange {
	was := apiwrite.Bool(record.Get("is_public"))
	public := was
	if in.Has("is_public") {
		public = apiwrite.Bool(in.Get("is_public"))
	}
	port := record.Get("public_port")
	if in.Has("public_port") {
		port = in.Get("public_port")
	}
	running := strings.HasPrefix(record.Text("status"), "running")
	settings := was && public && (PublicValueChanged(in, record, "public_port") || PublicValueChanged(in, record, "public_port_timeout"))
	change := ProxyChange{
		Port:           port,
		CheckPort:      public && (in.Has("is_public") || in.Has("public_port")),
		stateChanged:   was != public,
		requiresDeploy: settings || was != public,
		stopped:        public && !was && !running && record.Model.Type != "service_database",
	}
	switch {
	case was && !public:
		change.stop = true
	case public && !was || settings && running && apiwrite.Bool(port):
		change.start = true
	}
	return change
}

func (p ProxyChange) Authorize(c *apiwrite.Call, missing string) error {
	if p.requiresDeploy && !c.P.HasAbility("deploy") {
		return ProxyForbidden(missing, p.stateChanged)
	}
	return nil
}

func (p ProxyChange) Validate() error {
	if p.CheckPort && !apiwrite.Bool(p.Port) {
		return apiwrite.InvalidField("public_port", "A public port is required when the database is public.")
	}
	if p.stopped {
		return apiwrite.InvalidField("is_public", "Database must be started to be publicly accessible.")
	}
	return nil
}

func (p ProxyChange) Dispatch(u *apiwrite.Unit, database *apiwrite.Record) {
	if p.start {
		u.Dispatch(handoff.Job{Class: `App\Actions\Database\StartDatabaseProxy`, Args: handoff.Args{"database": database.Ref()}})
	} else if p.stop {
		u.Dispatch(handoff.Job{Class: `App\Actions\Database\StopDatabaseProxy`, Args: handoff.Args{"database": database.Ref()}})
	}
}
