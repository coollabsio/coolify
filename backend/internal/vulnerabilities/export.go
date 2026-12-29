package vulnerabilities

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phptime"
	"app/internal/phpvalue"
)

// FixStates are the labels of the fix states.
var FixStates = map[string]string{"fixed": "Fix available upstream", "no_fix": "No fix yet"}

// Severities are the severities of the findings list, worst first.
var Severities = []string{"critical", "high", "medium", "low", "unknown"}

// RowIgnore is the ignore that covers a finding.
type RowIgnore struct {
	Reason  string
	Expires *time.Time
}

// Level is the severity with a badge, or "unknown".
func (f HostFinding) Level() string {
	if severity := phpvalue.ASCIILower(f.Severity); slices.Contains(Severities, severity) {
		return severity
	}
	return "unknown"
}

// ExportRow is a finding of a copied or downloaded list (App\Services\ImageScan\FindingsExport).
type ExportRow struct {
	HostFinding
	// ShownID is the ID of the list, which can be an alias of the finding.
	ShownID, Image, State string
	Ignore                *RowIgnore
}

func ExportIDs(rows []ExportRow) string {
	ids := []string{}
	for _, row := range rows {
		if !slices.Contains(ids, row.ShownID) {
			ids = append(ids, row.ShownID)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	return strings.Join(ids, "\n") + "\n"
}

func (row ExportRow) severity() string {
	if level := row.Level(); level != "unknown" {
		return ucfirst(level)
	}
	return "Unknown"
}

var (
	markdownText  = strings.NewReplacer(`\`, `\\`, "|", `\|`, "\r", " ", "\n", " ")
	MarkdownLabel = strings.NewReplacer("[", `\[`, "]", `\]`)
)

// MarkdownCell cannot break a Markdown table.
func MarkdownCell(text string) string { return markdownText.Replace(phpvalue.Trim(text)) }

// thousands is number_format() for a count that is not negative.
func thousands(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// ExportMarkdown is a table with the title "<what> (<count> findings<scope>)".
func ExportMarkdown(what, scope string, rows []ExportRow, withImage, withReason bool) string {
	count := thousands(len(rows)) + " findings"
	switch len(rows) {
	case 0:
		// trans_choice() keeps the space after a range that does not match.
		count = " " + count
	case 1:
		count = "1 finding"
	}
	header := []string{"ID", "Severity", "Package", "Version", "Fixed in"}
	if withImage {
		header = append(header, "Image")
	}
	if withReason {
		header = append(header, "Ignored because")
	}
	lines := []string{"**" + MarkdownCell(what+" ("+count+scope+")") + "**", "", "| " + strings.Join(header, " | ") + " |", "|" + strings.Repeat(" --- |", len(header))}
	for _, row := range rows {
		id, severity := MarkdownCell(row.ShownID), row.severity()
		if url := advisoryURL(row.ShownID); url != nil {
			id = "[" + MarkdownLabel.Replace(id) + "](" + *url + ")"
		}
		if row.KEV {
			severity += ", known exploited"
		}
		cells := []string{id, severity, MarkdownCell(row.Package), MarkdownCell(row.Version), MarkdownCell(phpvalue.OrEmpty(row.FixedIn))}
		if withImage {
			cells = append(cells, MarkdownCell(row.Image))
		}
		if withReason {
			reason := ""
			if row.Ignore != nil {
				reason = MarkdownCell(row.Ignore.Reason)
			}
			cells = append(cells, reason)
		}
		lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
	}
	return strings.Join(lines, "\n") + "\n"
}

// entry has the fields of a finding in a file, in the order of the JSON file.
func (row ExportRow) entry() *apiwrite.Map {
	aliases, seen := []any{}, []string{row.ShownID}
	for _, alias := range append([]string{row.ID}, row.Aliases...) {
		if !slices.Contains(seen, alias) {
			seen, aliases = append(seen, alias), append(aliases, alias)
		}
	}
	number := func(value *float64) any {
		if value == nil {
			return nil
		}
		return *value
	}
	var url, fixedIn, ignored any
	if address := advisoryURL(row.ShownID); address != nil {
		url = *address
	}
	if text := phpvalue.OrEmpty(row.FixedIn); text != "" {
		fixedIn = text
	}
	if i := row.Ignore; i != nil {
		var until any
		if i.Expires != nil {
			until = i.Expires.UTC().Format(time.DateOnly)
		}
		ignored = apiwrite.M("reason", i.Reason, "until", until)
	}
	return apiwrite.M("id", row.ShownID, "aliases", aliases, "severity", row.severity(), "known_exploited", row.KEV, "package", row.Package, "version", row.Version,
		"fixed_in", fixedIn, "package_type", row.Type, "image", row.Image, "fix_state", FixStates[row.State], "epss", number(row.EPSS), "cvss", number(row.CVSS),
		"url", url, "summary", row.Summary, "ignored", ignored)
}

// csvCell writes a cell that a spreadsheet does not run as a formula.
func csvCell(value any) string {
	text := apiwrite.String(value)
	if yes, isBool := value.(bool); isBool {
		text = plural(yes, "yes", "no")
	}
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		text = "'" + text
	}
	if strings.ContainsAny(text, ",\"\n\r\t ") {
		return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
	}
	return text
}

func ExportCSV(rows []ExportRow) string {
	var out strings.Builder
	out.WriteString("id,severity,known_exploited,package,version,fixed_in,package_type,image,fix_state,epss,cvss,aliases,ignored_reason,ignored_until,url,summary\n")
	for _, row := range rows {
		entry := row.entry()
		aliases := []string{}
		for _, alias := range entry.Get("aliases").([]any) {
			aliases = append(aliases, alias.(string))
		}
		cells := []string{}
		for _, field := range []string{"id", "severity", "known_exploited", "package", "version", "fixed_in", "package_type", "image", "fix_state", "epss", "cvss"} {
			cells = append(cells, csvCell(entry.Get(field)))
		}
		ignored := entry.Get("ignored")
		cells = append(cells, csvCell(strings.Join(aliases, " ")), csvCell(get(ignored, "reason")), csvCell(get(ignored, "until")), csvCell(entry.Get("url")), csvCell(row.Summary))
		out.WriteString(strings.Join(cells, ",") + "\n")
	}
	return out.String()
}

var plainSlashes = strings.NewReplacer(`\\`, `\\`, `\/`, "/")

// ExportJSON is a file about a resource of a kind, for example "server".
func ExportJSON(kind, name, uuid string, now time.Time, rows []ExportRow) (string, error) {
	entries := []any{}
	for _, row := range rows {
		entries = append(entries, row.entry())
	}
	raw, err := apiwrite.Encode(apiwrite.M("resource", apiwrite.M("type", kind, "name", name, "uuid", uuid),
		"exported_at", phptime.ISO(now), "count", int64(len(rows)), "findings", entries))
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	err = json.Indent(&out, []byte(plainSlashes.Replace(string(raw))), "", "    ")
	return out.String() + "\n", err
}

func ucfirst(text string) string {
	if text == "" {
		return text
	}
	return phpvalue.UCFirst(text)
}

func plural(many bool, some, one string) string {
	if many {
		return some
	}
	return one
}
