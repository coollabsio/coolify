package envvars

import "app/internal/apiwrite"

// OwnerIn is OwnerOf for a resource without a row, which the caller creates in
// an environment.
func OwnerIn(u *apiwrite.Unit, resource *apiwrite.Record, environment int64) (*Owner, error) {
	o := &Owner{Record: resource, unit: u, Environment: environment}
	err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id,p.id,p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", environment).
		Scan(&o.Team, &o.Project, &o.ProjectUUID, &o.EnvironmentUUID)
	return o, err
}
