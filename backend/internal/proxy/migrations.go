package proxy

// WithoutDashboardLabels is removeLegacyTraefikDashboardLabels(), for the database migrations.
func WithoutDashboardLabels(configuration string) string {
	return withoutDashboardLabels(configuration)
}
