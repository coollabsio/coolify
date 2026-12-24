package compose

// RouterName is traefikSafeServiceNameSegment().
func RouterName(service string) string { return routerName(service) }
