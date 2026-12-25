package serverupdates

import (
	"encoding/xml"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

type (
	object = apiwrite.Map
	// update is one package with a newer version.
	update = *object
)

func pkg(u update) string { return apiwrite.String(u.Get("package")) }

func list(updates []update) []any {
	values := make([]any, len(updates))
	for i, u := range updates {
		values[i] = u
	}
	return values
}

// result has the keys in the order of PHP, because the saved JSON keeps it.
func result(updates []update) *object {
	return apiwrite.M("total_updates", len(updates), "updates", list(updates))
}

func updatesOf(out *object) []update {
	values, _ := out.Get("updates").([]any)
	updates := make([]update, len(values))
	for i, value := range values {
		updates[i], _ = value.(*object)
	}
	return updates
}

func parse(output, pattern string, names ...string) (updates []update, unparsed []any) {
	line := regexp.MustCompile(pattern)
	for text := range strings.SplitSeq(output, "\n") {
		if text == "" || text == "0" {
			continue
		}
		match := line.FindStringSubmatch(text)
		if match == nil {
			unparsed = append(unparsed, text)
			continue
		}
		u := apiwrite.M()
		for i, name := range names {
			u.Set(name, match[i+1])
		}
		updates = append(updates, u)
	}
	return updates, unparsed
}

func parseApt(output string) []update {
	updates, _ := parse(output, `^(.+?)/(\S+)\s+(\S+)\s+(\S+)\s+\[upgradable from: (.+?)\]`, "package", "repository", "new_version", "architecture", "current_version")
	return slices.DeleteFunc(updates, func(u update) bool { return strings.Contains(pkg(u), "Listing...") })
}

func parsePacman(output string) *object {
	updates, unparsed := parse(output, `^(\S+)\s+(\S+)\s+->\s+(\S+)$`, "package", "current_version", "new_version")
	for _, u := range updates {
		u.Set("architecture", "unknown")
		u.Set("repository", "unknown")
	}
	out := result(updates)
	if len(unparsed) > 0 {
		out.Set("unparsed_lines", unparsed)
	}
	return out
}

func parseApk(output string) []update {
	updates, _ := parse(output, `^(.+)-([0-9]\S*) (\S+) \{\S+\} \([^)]+\) \[upgradable from: .+?-([0-9][^\]]+)\]$`, "package", "new_version", "architecture", "current_version")
	return updates
}

func parseDnf(output, installed string) []update {
	versions := map[string]string{}
	for line := range strings.SplitSeq(installed, "\n") {
		if parts := strings.Fields(line); len(parts) == 3 {
			versions[parts[0]+"."+parts[1]] = parts[2]
		}
	}
	var updates []update
	index := map[string]int{}
	for line := range strings.SplitSeq(output, "\n") {
		parts := strings.Fields(line)
		if len(parts) != 4 {
			continue
		}
		key := parts[0] + "." + parts[1]
		current, found := versions[key]
		if !found {
			current = "unknown"
		}
		u := apiwrite.M("package", parts[0], "new_version", strings.TrimPrefix(parts[2], "0:"), "repository", parts[3], "architecture", parts[1], "current_version", current)
		if i, found := index[key]; found {
			updates[i] = u
			continue
		}
		index[key] = len(updates)
		updates = append(updates, u)
	}
	return updates
}

func parseZypper(output string) (*object, error) {
	if output == "" {
		out := result(nil)
		out.Set("error", "Failed to parse XML output")
		return out, nil
	}
	if text := strings.TrimLeft(output, " \t\r\n"); !strings.HasPrefix(text, "<") {
		// A message instead of XML, for example of a wrapper script. The text is that of the XML parser of PHP.
		line := 1 + strings.Count(output[:len(output)-len(text)], "\n")
		out := result(nil)
		out.Set("error", "Error parsing zypper output: simplexml_load_string(): Entity: line "+strconv.Itoa(line)+": parser error : Start tag expected, '<' not found")
		return out, nil
	}
	var updates []update
	var names []string
	decoder := xml.NewDecoder(strings.NewReader(output))
	var current update
	var sources int
	depth := func(n int) string { // The name of the parent, n levels up.
		if len(names) < n {
			return ""
		}
		return names[len(names)-n]
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF && len(names) == 0 && decoder.InputOffset() > 0 {
			return result(updates), nil
		}
		if err != nil {
			out := result(nil)
			out.Set("error", "Error parsing zypper output: "+err.Error())
			return out, nil
		}
		switch t := token.(type) {
		case xml.StartElement:
			attribute := func(name string) string {
				for _, a := range t.Attr {
					if a.Name.Local == name && a.Name.Space == "" {
						return a.Value
					}
				}
				return ""
			}
			switch {
			case t.Name.Local == "update" && depth(1) == "update-list":
				sources = 0
				current = apiwrite.M("package", attribute("name"), "new_version", attribute("edition"), "current_version", attribute("edition-old"),
					"architecture", attribute("arch"), "repository", "", "summary", "", "description", "")
				updates = append(updates, current)
			case t.Name.Local == "source" && depth(1) == "update" && depth(2) == "update-list":
				if sources++; sources == 1 {
					current.Set("repository", attribute("alias"))
				}
			}
			names = append(names, t.Name.Local)
		case xml.EndElement:
			names = names[:len(names)-1]
		case xml.CharData:
			if name := depth(1); (name == "summary" || name == "description") && depth(2) == "update" && depth(3) == "update-list" {
				current.Set(name, apiwrite.String(current.Get(name))+string(t))
			}
		}
	}
}

var (
	dnfAdvisory    = regexp.MustCompile(`^(.+)-[^-/]+-[^-/]+\.[A-Za-z0-9_]+$`)
	zypperUpgrades = regexp.MustCompile(`(?s)<to-upgrade>(.*?)</to-upgrade>`)
	zypperSolvable = regexp.MustCompile(`<solvable\b[^>]*>`)
	zypperPackage  = regexp.MustCompile(`\bkind="package"`)
	zypperName     = regexp.MustCompile(`\bname="([^"]+)"`)
	aptSummary     = regexp.MustCompile(`(?m)^\d+ upgraded,`)
	aptInstall     = regexp.MustCompile(`(?m)^Inst ([^\s:]+)`)
	aptHold        = regexp.MustCompile(`(?m)^([^\s:]+)`)
	apkSummary     = regexp.MustCompile(`(?m)^OK: `)
	apkUpgrade     = regexp.MustCompile(`(?m)^\(\s*\d+/\d+\) Upgrading (\S+) \(`)
	amazonCurrent  = regexp.MustCompile(`(?m)^CURRENT\|([0-9.]+)$`)
	amazonLatest   = regexp.MustCompile(`(?m)^LATEST\|([0-9.]+)$`)
	epoch          = regexp.MustCompile(`^\d+:`)
	lineEnd        = regexp.MustCompile(`\r\n|[\n\v\f\r]`)
)

func firstGroups(pattern *regexp.Regexp, text string) []string {
	names := []string{}
	for _, match := range pattern.FindAllStringSubmatch(text, -1) {
		names = append(names, match[1])
	}
	return names
}

// dnfSecurityPackages are the package names in the security advisories.
func dnfSecurityPackages(output string) []string {
	names := []string{}
	for _, token := range strings.Fields(output) {
		if match := dnfAdvisory.FindStringSubmatch(token); match != nil {
			names = append(names, match[1])
		}
	}
	return names
}

func zypperSecurityPackages(output string) []string {
	names := []string{}
	for _, block := range firstGroups(zypperUpgrades, output) {
		for _, solvable := range zypperSolvable.FindAllString(block, -1) {
			if name := zypperName.FindStringSubmatch(solvable); name != nil && zypperPackage.MatchString(solvable) {
				names = append(names, name[1])
			}
		}
	}
	return names
}

// aptHeldPackages gives the reason for each update that apt does not install. A simulation without its summary line
// failed and tells nothing.
func aptHeldPackages(held, upgrade, upgradeWithPhased string) map[string]string {
	reasons := map[string]string{}
	if aptSummary.MatchString(upgrade) && aptSummary.MatchString(upgradeWithPhased) {
		installed := firstGroups(aptInstall, upgrade)
		for _, name := range firstGroups(aptInstall, upgradeWithPhased) {
			if !slices.Contains(installed, name) {
				reasons[name] = "phased"
			}
		}
	}
	for _, name := range firstGroups(aptHold, held) {
		reasons[name] = "held"
	}
	return reasons
}

func apkHeldPackages(updates []update, simulation string) map[string]string {
	reasons := map[string]string{}
	if !apkSummary.MatchString(simulation) {
		return reasons
	}
	upgraded := firstGroups(apkUpgrade, simulation)
	for _, u := range updates {
		if !slices.Contains(upgraded, pkg(u)) {
			reasons[pkg(u)] = "held"
		}
	}
	return reasons
}

// separateHeld moves the updates that the package manager does not install to held_updates.
func separateHeld(updates []update, reasons map[string]string) *object {
	var open, held []update
	for _, u := range updates {
		if reason := reasons[pkg(u)]; reason != "" {
			u.Set("held_reason", reason)
			held = append(held, u)
		} else {
			open = append(open, u)
		}
	}
	out := result(open)
	out.Set("held_updates", list(held))
	return out
}

// addDetails is addUpdateDetails(). A nil security list means that the package manager cannot tell.
func addDetails(out *object, manager string, security []string) {
	count := 0
	updates := updatesOf(out)
	for _, u := range updates {
		isSecurity := slices.Contains(security, pkg(u))
		if manager == "apt" {
			isSecurity = slices.ContainsFunc(strings.Split(apiwrite.String(u.Get("repository")), ","), func(suite string) bool { return strings.HasSuffix(suite, "-security") })
		}
		if isSecurity {
			count++
		}
		u.Set("security", isSecurity)
		u.Set("risk", riskOf(manager, pkg(u)))
	}
	out.Set("updates", list(updates))
	if manager == "apt" || security != nil {
		out.Set("security_updates", count)
	} else {
		out.Set("security_updates", nil)
	}
}

func riskOf(manager, name string) any {
	for _, risk := range riskyPackages[manager] {
		for _, pattern := range risk.patterns {
			// No package name has a slash, so path.Match is fnmatch().
			if matched, _ := path.Match(pattern, name); matched {
				return risk.name
			}
		}
	}
	return nil
}

func rebootStatus(output string) any {
	switch {
	case strings.Contains(output, "REBOOT=yes"):
		return true
	case strings.Contains(output, "REBOOT=no"):
		return false
	}
	return nil
}

func parseKernels(output string) any {
	var running, boot any
	installed := []any{}
	newest := ""
	var newestRelease any
	for _, line := range lineEnd.Split(output, -1) {
		parts := append(strings.Split(phpvalue.Trim(line), "|"), "", "", "")
		filled := func(i int) bool { return phpvalue.Trim(parts[i]) != "" }
		switch {
		case parts[0] == "RUNNING" && filled(1):
			running = parts[1]
		case parts[0] == "BOOT" && filled(1):
			boot = parts[1]
		case parts[0] == "KERNEL" && filled(1) && filled(2):
			release := strings.TrimPrefix(parts[1], "linux-image-")
			if filled(3) {
				release = parts[2] + "." + parts[3]
			}
			installed = append(installed, apiwrite.M("package", parts[1], "version", parts[2], "release", release))
			if version := epoch.ReplaceAllString(parts[2], ""); newestRelease == nil || phpvalue.CompareVersions(version, newest) >= 0 {
				newest, newestRelease = version, release
			}
		}
	}
	if running == nil {
		return nil
	}
	if boot == "newest" {
		boot = newestRelease
	}
	return apiwrite.M("running", running, "boot", boot, "installed", installed)
}

// newerAmazonLinux is the newest Amazon Linux 2023 release when it is newer than the installed one.
func newerAmazonLinux(output string) any {
	current, latest := amazonCurrent.FindStringSubmatch(output), amazonLatest.FindStringSubmatch(output)
	if current == nil || latest == nil || phpvalue.CompareVersions(latest[1], current[1]) <= 0 {
		return nil
	}
	return latest[1]
}
