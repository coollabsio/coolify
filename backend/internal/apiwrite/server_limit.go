package apiwrite

// ServerLimitReached is Team::serverLimitReached(). Only Coolify Cloud has a limit.
func (u *Unit) ServerLimitReached(team int64) (reached bool, err error) {
	if !u.Cloud || team == 0 {
		return false, nil
	}
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT (SELECT count(*) FROM servers s WHERE s.team_id=t.id AND s.deleted_at IS NULL
 AND COALESCE(s.server_metadata#>>'{transfer,status}','')<>'transferred')>=COALESCE(t.custom_server_limit,2) FROM teams t WHERE t.id=$1`, team).Scan(&reached)
	return reached, err
}

// CreateServerWithinLimit is Team::createServerWithinLimit(). It locks the team
// until the commit, so two requests cannot both use the last slot. The record is
// nil when the limit is reached.
func (u *Unit) CreateServerWithinLimit(team int64, attributes *Map) (*Record, error) {
	if _, err := u.Tx.ExecContext(u.Ctx, "SELECT 1 FROM teams WHERE id=$1 FOR UPDATE", team); err != nil {
		return nil, err
	}
	if reached, err := u.ServerLimitReached(team); err != nil || reached {
		return nil, err
	}
	return u.Create("server", attributes)
}
