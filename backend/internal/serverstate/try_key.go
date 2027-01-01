package serverstate

import (
	"context"
	"database/sql"
)

// CheckNewKey is validateConnection(justCheckingNewKey: true) with another key and, unless it is "", another user. problem is ""
// when the login works. After a failure it checks the saved login again, because the server keeps it.
func (e *Env) CheckNewKey(ctx context.Context, s *Server, privateKeyID int64, user string) (problem string, err error) {
	base, probe := *s.Server, *s
	base.PrivateKeyID = sql.NullInt64{Int64: privateKeyID, Valid: true}
	if user != "" {
		base.User = user
	}
	probe.Server = &base
	problem, err = e.validate(ctx, &probe, true)
	s.Settings = base.Settings
	if err == nil && problem != "" {
		_, err = e.ValidateConnection(ctx, s)
	}
	return problem, err
}
