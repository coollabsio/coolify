package imagescan

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
)

// Finding is one known vulnerability of a package.
type Finding struct {
	ID, Severity, Package, Version, Type, Artifact string
	FixState, Summary, Title, DisplayID            string
	Namespace, MatchType                           string
	Aliases                                        []string
	FixedIn                                        string // Empty without a fix.
	KEV                                            bool
	EPSS, Risk, CVSS                               *float64

	Signal   string // exploited, likely or empty.
	Relevant bool
}

func orNull(number *float64) any {
	if number == nil {
		return nil
	}
	return *number
}

// stored is Finding::toArray().
func (f Finding) stored() *apiwrite.Map {
	aliases := make([]any, len(f.Aliases))
	for i, alias := range f.Aliases {
		aliases[i] = alias
	}
	var fixed any
	if f.FixedIn != "" {
		fixed = f.FixedIn
	}
	return apiwrite.M("id", f.ID, "aliases", aliases, "severity", f.Severity, "package", f.Package, "version", f.Version, "type", f.Type,
		"artifactId", f.Artifact, "fixedIn", fixed, "fixState", f.FixState, "kev", f.KEV, "epss", orNull(f.EPSS), "risk", orNull(f.Risk),
		"summary", f.Summary, "layer", "app", "cvssScore", orNull(f.CVSS), "title", f.Title, "displayId", f.DisplayID,
		"namespace", f.Namespace, "matchType", f.MatchType)
}

func (f Finding) signalRank() int {
	switch f.Signal {
	case "exploited":
		return 0
	case "likely":
		return 1
	}
	return 2
}

func (f Finding) risk() float64 {
	if f.Risk == nil {
		return 0
	}
	return *f.Risk
}

// Report is the output of the template grype.tmpl.
type Report struct {
	Findings  []Finding
	Truncated bool
	EOL       *apiwrite.Map // name and version of a distribution without support.
}

// parseReport is GrypeReportParser::parse(). Over the limit it keeps the findings that matter most.
func parseReport(text string, limit int) Report {
	var report Report
	if len(text) > outputLimit {
		return Report{Truncated: true}
	}
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.Trim(line, " \t\n\r\x00\v"); line == "" {
			continue
		}
		value, err := apiwrite.Decode([]byte(line))
		row, ok := value.(*apiwrite.Map)
		if err != nil || !ok {
			continue
		}
		if row.Has("eol") && !row.Has("id") {
			report.EOL = nil
			if eol, ok := row.Get("eol").(*apiwrite.Map); ok {
				if name := field(eol, "name", 64); name != "" {
					report.EOL = apiwrite.M("name", name, "version", field(eol, "version", 64))
				}
			}
			continue
		}
		if f, ok := readFinding(row); ok {
			report.Findings = append(report.Findings, f)
		}
	}
	if len(report.Findings) > limit {
		slices.SortStableFunc(report.Findings, func(a, b Finding) int {
			return cmp.Or(cmp.Compare(a.signalRank(), b.signalRank()), cmp.Compare(b.risk(), a.risk()))
		})
		report.Findings, report.Truncated = report.Findings[:limit], true
	}
	return report
}

func scalar(value any, limit int) string {
	switch value.(type) {
	case string, int64, float64:
		return clean(apiwrite.String(value), limit)
	}
	return ""
}

func field(row *apiwrite.Map, name string, limit int) string { return scalar(row.Get(name), limit) }

var plainNumber = regexp.MustCompile(`^\s*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?\s*$`)

// number is is_numeric($value) ? (float) $value : null.
func number(value any) *float64 {
	switch value := value.(type) {
	case int64:
		return new(float64(value))
	case float64:
		return &value
	case string:
		if plainNumber.MatchString(value) {
			parsed, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
			return &parsed
		}
	}
	return nil
}

var (
	findingID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	cveID     = regexp.MustCompile(`(?i)^CVE-[0-9]{4}-[0-9]{4,}$`)
)

func readFinding(row *apiwrite.Map) (Finding, bool) {
	f := Finding{ID: field(row, "id", 256), Severity: strings.ToLower(field(row, "sev", 16)), FixState: field(row, "fix", 32), FixedIn: field(row, "sugg", 128),
		Package: field(row, "pkg", 214), Version: field(row, "ver", 128), Type: field(row, "type", 32), Artifact: field(row, "art", 64),
		Namespace: field(row, "ns", 128), MatchType: field(row, "mt", 64), Summary: field(row, "desc", 300),
		KEV: row.Get("kev") == true, EPSS: number(row.Get("epss")), Risk: number(row.Get("risk"))}
	if !findingID.MatchString(f.ID) {
		return f, false
	}
	if f.Severity == "negligible" {
		f.Severity = "low"
	}
	if !slices.Contains([]string{"critical", "high", "medium", "low"}, f.Severity) {
		f.Severity = "unknown"
	}
	if versions, _ := row.Get("fixv").([]any); f.FixedIn == "" && f.FixState == "fixed" && len(versions) > 0 {
		f.FixedIn = scalar(versions[0], 128)
	}
	related, _ := row.Get("rel").([]any)
	for _, value := range related {
		if alias := scalar(value, 64); alias != "" && alias != f.ID && !slices.Contains(f.Aliases, alias) {
			f.Aliases = append(f.Aliases, alias)
		}
	}
	f.DisplayID = f.ID
	for _, id := range append([]string{f.ID}, f.Aliases...) {
		if cveID.MatchString(id) {
			f.DisplayID = id
			break
		}
	}
	description, _ := row.Get("desc").(string)
	relatedDescription, _ := row.Get("rdesc").(string)
	f.CVSS = score(row.Get("cvss"), row.Get("rcvss"), f.Namespace)
	f.Title = title(description, relatedDescription, f.Package, f.Version, f.Severity)
	f.Signal, f.Relevant = apivulnerabilities.Judge(f.KEV, f.EPSS, f.CVSS, f.Severity, f.Namespace, f.Type)
	return f, true
}

type cvss struct {
	nvd            bool
	version, score float64
}

func scores(value any) (entries []cvss) {
	list, _ := value.([]any)
	for _, item := range list[:min(len(list), 32)] {
		entry, ok := item.(*apiwrite.Map)
		if !ok {
			continue
		}
		score, version := number(entry.Get("score")), number(entry.Get("version"))
		if score == nil || version == nil || *version < 3 || *score <= 0 || *score > 10 {
			continue
		}
		entries = append(entries, cvss{strings.Contains(strings.ToLower(field(entry, "source", 128)), "nvd"), *version, *score})
	}
	return entries
}

// score is the newest CVSS score of the own source of a finding, then the one of NVD.
func score(own, related any, namespace string) *float64 {
	fromNVD := strings.HasPrefix(strings.ToLower(namespace), "nvd")
	best := func(entries []cvss, accept func(cvss) bool) *float64 {
		found := cvss{version: math.Inf(-1)}
		for _, entry := range entries {
			if accept(entry) && (entry.version > found.version || entry.version == found.version && entry.nvd && !found.nvd) {
				found = entry
			}
		}
		if math.IsInf(found.version, -1) {
			return nil
		}
		return &found.score
	}
	mine := scores(own)
	if found := best(mine, func(entry cvss) bool { return fromNVD || !entry.nvd }); found != nil {
		return found
	}
	return best(append(mine, scores(related)...), func(entry cvss) bool { return entry.nvd })
}
