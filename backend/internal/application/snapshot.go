package application

import "app/internal/apiwrite"

// Change is the ConfigurationDiff between the last successful deployment and the application now.
type Change struct{ unknown, build bool }

// Unknown is isLegacyFallback(): the last deployment stored no snapshot.
func (c Change) Unknown() bool { return c.unknown }

// RequiresBuild is requiresBuild().
func (c Change) RequiresBuild() bool { return c.build }

// PendingChange is pendingDeploymentConfigurationDiff().
func PendingChange(u *apiwrite.Unit, app *apiwrite.Record) (Change, error) { panic("not ported") }

// MarkDeploymentApplied is markDeploymentConfigurationApplied($deployment). The caller refreshed both records.
func MarkDeploymentApplied(u *apiwrite.Unit, app, deployment *apiwrite.Record) error { panic("not ported") }
