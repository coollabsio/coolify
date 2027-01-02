package vulnerabilities

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// HostFinding is a finding in the packages of the operating system of a server.
type HostFinding struct {
	ID, DisplayID, Package, Version, Type, ArtifactID string
	Severity, Title, Summary                          string
	Aliases                                           []string
	FixedIn                                           *string
	KEV                                               bool
	// Signal is "exploited", "likely" or "".
	Signal     string
	EPSS, CVSS *float64
}

// HostFindings reads the findings column of a host scan.
func HostFindings(raw []byte) ([]HostFinding, error) {
	if raw == nil {
		return nil, nil
	}
	data, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, err
	}
	var found []HostFinding
	for _, row := range phpvalue.ArrayItems(data) {
		f := readFinding(row)
		found = append(found, HostFinding{ID: f.id, DisplayID: f.displayID, Package: f.pkg, Version: f.version, Type: f.kind,
			ArtifactID: apiwrite.String(get(row, "artifactId")), Severity: f.severity, Title: f.title, Summary: apiwrite.String(get(row, "summary")),
			Aliases: f.aliases, FixedIn: f.fixedIn, KEV: f.kev, Signal: f.signal(), EPSS: f.epss, CVSS: f.cvss})
	}
	return found, nil
}

// AdvisoryURL is ResourceScans::advisoryUrl(), or nil for an ID without a page.
func AdvisoryURL(id string) *string { return advisoryURL(id) }

// IsAdvisoryID reports an ID that is safe in a link.
func IsAdvisoryID(id string) bool { return advisoryID.MatchString(id) }

// Likelihood is ResourceScans::exploitLikelihood(), or "" without an EPSS score.
func (f HostFinding) Likelihood() string {
	switch {
	case f.EPSS == nil:
		return ""
	case *f.EPSS < 0.1:
		return "low"
	case *f.EPSS < 0.5:
		return "medium"
	}
	return "high"
}
