package models

import (
	"context"

	"app/internal/apiwrite"
)

// Owned is implemented by the models that belong to a team. TeamCondition is the SQL that keeps the rows of the team $1.
//
// The functions below read only rows of one team. The team is always $1, so the arguments of the condition start at $2:
// models.LoadOwned[models.Tag](ctx, team, "uuid=$2", uuid), or "true" for all rows of the team. They do not check the access grants of a member or a token.
type Owned interface {
	Model
	TeamCondition() string
}

const (
	ownTeam        = "team_id=$1"
	ownServer      = "server_id IN (SELECT id FROM servers WHERE team_id=$1)"
	ownEnvironment = "environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1)"
	ownService     = "service_id IN (SELECT id FROM services WHERE " + ownEnvironment + ")"
)

func (CloudInitScript) TeamCondition() string           { return ownTeam }
func (CloudProviderToken) TeamCondition() string        { return ownTeam }
func (IntegrationToken) TeamCondition() string          { return ownTeam }
func (PrivateKey) TeamCondition() string                { return ownTeam }
func (Project) TeamCondition() string                   { return ownTeam }
func (S3Storage) TeamCondition() string                 { return ownTeam }
func (Server) TeamCondition() string                    { return ownTeam }
func (Tag) TeamCondition() string                       { return ownTeam }
func (BackupScheduleColumns) TeamCondition() string     { return ownTeam }
func (ImageScanIgnore) TeamCondition() string           { return ownTeam }
func (ManagedDnsRecord) TeamCondition() string          { return ownTeam }
func (SharedEnvironmentVariable) TeamCondition() string { return ownTeam }
func (Subscription) TeamCondition() string              { return ownTeam }
func (TeamInvitation) TeamCondition() string            { return ownTeam }
func (TrustedPublisher) TeamCondition() string          { return ownTeam }
func (DestinationColumns) TeamCondition() string        { return ownServer }
func (Application) TeamCondition() string               { return ownEnvironment }
func (DatabaseColumns) TeamCondition() string           { return ownEnvironment }
func (Service) TeamCondition() string                   { return ownEnvironment }
func (EnvironmentConfigLink) TeamCondition() string     { return ownEnvironment }
func (ServiceApplication) TeamCondition() string        { return ownService }

func (Environment) TeamCondition() string {
	return "project_id IN (SELECT id FROM projects WHERE team_id=$1)"
}

func (EnvironmentConfigRevision) TeamCondition() string {
	return "link_id IN (SELECT id FROM environment_config_links WHERE " + ownEnvironment + ")"
}

// A database part belongs to a service, or to a Compose application.
func (ServiceDatabase) TeamCondition() string {
	return "(" + ownService + " OR application_id IN (SELECT id FROM applications WHERE " + ownEnvironment + "))"
}

// A deployment also belongs to the team when its application is in the trash.
func (ApplicationDeploymentQueue) TeamCondition() string {
	return "application_id IN (SELECT id::text FROM applications WHERE " + ownEnvironment + ")"
}

// LoadOwned is Load in one team.
func LoadOwned[T Owned](ctx context.Context, team int64, condition string, args ...any) (*T, error) {
	return Load[T](ctx, inTeam[T](condition), withTeam(team, args)...)
}

// FirstOwned is First in one team.
func FirstOwned[T Owned](ctx context.Context, team int64, order, condition string, args ...any) (*T, error) {
	return First[T](ctx, order, inTeam[T](condition), withTeam(team, args)...)
}

// ListOwned is List in one team.
func ListOwned[T Owned](ctx context.Context, team int64, order, condition string, args ...any) ([]*T, error) {
	return List[T](ctx, order, inTeam[T](condition), withTeam(team, args)...)
}

// ExistsOwned is Exists in one team.
func ExistsOwned[T Owned](ctx context.Context, team int64, condition string, args ...any) (bool, error) {
	return Exists[T](ctx, inTeam[T](condition), withTeam(team, args)...)
}

// CountOwned is Count in one team.
func CountOwned[T Owned](ctx context.Context, team int64, condition string, args ...any) (int, error) {
	return Count[T](ctx, inTeam[T](condition), withTeam(team, args)...)
}

// ValueOwned is Value in one team.
func ValueOwned[T Owned, V any](ctx context.Context, team int64, name, condition string, args ...any) (V, error) {
	return Value[T, V](ctx, name, inTeam[T](condition), withTeam(team, args)...)
}

// PluckOwned is Pluck in one team.
func PluckOwned[T Owned, V any](ctx context.Context, team int64, name, order, condition string, args ...any) ([]V, error) {
	return Pluck[T, V](ctx, name, order, inTeam[T](condition), withTeam(team, args)...)
}

// DeleteWhereOwned is DeleteWhere in one team.
func DeleteWhereOwned[T Owned](ctx context.Context, team int64, condition string, args ...any) (int64, error) {
	return DeleteWhere[T](ctx, inTeam[T](condition), withTeam(team, args)...)
}

// LoadOwnedRecord is LoadOwned for code that takes a record.
func LoadOwnedRecord[T Owned](u *apiwrite.Unit, team int64, condition string, args ...any) (*apiwrite.Record, error) {
	return u.Load((*new(T)).RecordKind(), inTeam[T](condition), withTeam(team, args)...)
}

// ListOwnedRecords is ListOwned for code that takes records.
func ListOwnedRecords[T Owned](u *apiwrite.Unit, team int64, order, condition string, args ...any) ([]*apiwrite.Record, error) {
	return u.List((*new(T)).RecordKind(), order, inTeam[T](condition), withTeam(team, args)...)
}

func inTeam[T Owned](condition string) string {
	return (*new(T)).TeamCondition() + " AND (" + condition + ")"
}

func withTeam(team int64, args []any) []any { return append([]any{team}, args...) }
