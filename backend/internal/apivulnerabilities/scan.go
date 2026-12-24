package apivulnerabilities

// Judge is SecurityRules::exploitSignal() and isRelevant() for a finding that no team can ignore, such as one of a server package.
func Judge(kev bool, epss, cvss *float64, severity, namespace, kind string) (signal string, relevant bool) {
	f := finding{kev: kev, epss: epss, cvss: cvss, severity: severity, namespace: namespace, kind: kind}
	return f.signal(), relevance{}.relevant(f)
}

// TidyTitle is ScannerText::tidyTitle().
func TidyTitle(text string) string { return tidyTitle(text) }

// FallbackTitle is ScannerText::fallbackTitle().
func FallbackTitle(pkg, version, severity string) string {
	return fallbackTitle(finding{pkg: pkg, version: version, severity: severity})
}
