package serverstate

import (
	"context"
	"database/sql"
)

// TryKey is validateConnection(justCheckingNewKey: true) with another key. problem is "" when the login works.
func (e *Env) TryKey(ctx context.Context, s *Server, privateKeyID int64) (problem string, err error) {
	base, probe := *s.Server, *s
	base.PrivateKeyID = sql.NullInt64{Int64: privateKeyID, Valid: true}
	probe.Server = &base
	problem, err = e.validate(ctx, &probe, true)
	s.Settings = base.Settings
	return problem, err
}
