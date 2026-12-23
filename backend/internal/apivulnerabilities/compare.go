package apivulnerabilities

// CompareVersions is version_compare() of PHP. It returns -1, 0 or 1.
func CompareVersions(a, b string) int { return compareVersions(a, b) }
