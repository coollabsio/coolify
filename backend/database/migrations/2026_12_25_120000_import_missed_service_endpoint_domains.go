package migrations

import "context"

// Repeat the import for upgrades where the earlier migration ran without is_domain_removed.
func importMissedServiceEndpointDomains(ctx context.Context) error {
	return importServices(newRun(ctx))
}
