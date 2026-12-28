package vulnerabilities

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phptime"
	"app/internal/phpvalue"
)

const (
	builderText = "A fix exists, but it reaches this app only with a builder update in a Coolify release. To choose the base image yourself, use the Dockerfile build pack."
	majorNote   = " This is a major version change. Check for breaking changes."
	redeploy    = "Redeploy this app to pull it."
)

// andList joins texts as "a", "a and b" or "a, b, and c".
func andList(list []string) string {
	if len(list) < 3 {
		return strings.Join(list, " and ")
	}
	return strings.Join(list[:len(list)-1], ", ") + ", and " + list[len(list)-1]
}

// agoOf gives " 2 hours ago" for a stored time, or "" without one.
func agoOf(value any, now time.Time) string {
	text, _ := value.(string)
	if text == "" {
		return ""
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return " a while ago"
	}
	return " " + phptime.Ago(at, now)
}

// sentences writes the texts of one image row (App\Services\ImageScan\SecuritySentences). scan is nil for an image without a
// current result.
type sentences struct {
	security
	scan *scan
	ref  string
	top  []reason // The listed problems.
	more int64    // The other problems that the primary action fixes.
	now  time.Time
}

func newSentences(s security, scan *scan, ref string, now time.Time) sentences {
	t := sentences{security: s, scan: scan, ref: ref, now: now, top: storedReasons(s.why())}
	if s.isUpdate(s.actionStatus) && len(s.entries) > 0 {
		t.more = max(0, s.entries[0].relevant-s.entries[0].leavesEOL-int64(len(t.top)))
	}
	return t
}

func (security) isUpdate(status string) bool {
	return status == "update_now" || status == "update_available"
}

func (t sentences) primary() *entry {
	if len(t.entries) == 0 {
		return nil
	}
	return &t.entries[0]
}

// fixedByPrimary counts the problems of the status that the primary action fixes.
func (t sentences) fixedByPrimary() int64 {
	e := t.primary()
	switch {
	case e == nil:
	case t.actionStatus == "update_now":
		return e.signal
	case t.actionStatus == "update_available":
		return e.critical + e.high + e.medium
	}
	return 0
}

func (t sentences) unfixedAttacks() bool { return t.counts.signalUnfixed > 0 && t.isUpdate(t.status) }

func (t sentences) subject() string {
	if t.builtByCoolify() {
		return "This app"
	}
	return t.ref
}

// builtByCoolify reports an image with a commit as its tag.
func (t sentences) builtByCoolify() bool {
	return t.scan != nil && slices.Contains([]string{"dockerfile", "compose", "builder"}, t.scan.imageKind())
}

func (t sentences) image() string {
	problems, use := problemCount(int(t.problems)), plural(t.anyExploited, "are using", "are likely to use")
	switch t.status {
	case "update_now":
		return t.updateNow(problems, use)
	case "update_available":
		return t.updateAvailable()
	case "no_fix":
		if t.builderImage {
			return t.subject() + " has " + problems + " that attackers " + use + ". " + builderText
		}
		return t.subject() + " has " + problems + " that attackers " + use + ". " + t.noFixState()
	case "ok":
		return t.subject() + " needs no action."
	case "check_needed":
		return t.subject() + " needs another check: " + t.checkText() + "."
	}
	return t.subject() + " has not been checked yet."
}

func (t sentences) checkText() string {
	if t.reason == "stale" && t.checkedAt != nil {
		return "the last check was " + phptime.Ago(*t.checkedAt, t.now)
	}
	return t.reasonText()
}

func (t sentences) updateNow(problems, use string) string {
	headline := t.subject() + " has " + problems + " that attackers " + use + "."
	e := t.primary()
	if e == nil {
		return headline
	}
	fixed, what := t.fixedByPrimary(), plural(t.problems == 1, "it", "them")
	if fixed > 0 && fixed < t.problems {
		what = strconv.FormatInt(fixed, 10) + " of them"
	}
	sentence := e.Sentence
	switch {
	case sentence == coolifyText:
	case e.Type == "update_image" && strings.HasPrefix(sentence, "Update ") && strings.HasSuffix(sentence, "."):
		sentence = strings.TrimSuffix(sentence, ".") + " to fix " + what + "."
	case e.Type == "pull_latest":
		pull := "Pull it and restart."
		if strings.Contains(sentence, redeploy) {
			pull = redeploy
		} else if strings.HasSuffix(sentence, " and redeploy.") {
			pull = "Pull it and redeploy."
		}
		sentence = "A newer build fixes " + what + ". " + pull
	}
	return phpvalue.Trim(headline + " " + sentence + " " + t.eolSentence())
}

func (t sentences) updateAvailable() string {
	e, fixed := t.primary(), max(1, t.fixedByPrimary())
	var critical, high, medium int64
	if e != nil {
		critical, high, medium = e.critical, e.high, e.medium
	}
	only := ""
	switch {
	case critical > 0 && high == 0 && medium == 0:
		only = "critical"
	case medium > 0 && critical == 0 && high == 0:
		only = "medium"
	}
	var problems string
	switch {
	case fixed == 1 && only == "":
		problems = "a serious problem"
	case fixed == 1:
		problems = "a " + only + " problem"
	case only != "":
		problems = fmt.Sprintf("%d %s problems", fixed, only)
	default:
		var parts []string
		for _, part := range []struct {
			count int64
			name  string
		}{{critical, "critical"}, {high, "high"}, {medium, "medium"}} {
			if part.count > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", part.count, part.name))
			}
		}
		problems = fmt.Sprintf("%d %s", fixed, plural(medium > 0, "problems", "serious problems"))
		if len(parts) > 0 {
			problems += " (" + strings.Join(parts, ", ") + ")"
		}
	}
	it := plural(fixed == 1, "it", "them")
	subject, sentence, note, kind := t.subject(), "", "", ""
	if e != nil {
		sentence, kind = e.Sentence, e.Type
	}
	if short, major := strings.CutSuffix(sentence, majorNote); major {
		sentence, note = short, majorNote
	}
	text := subject + " has " + problems + "."
	switch {
	case e == nil:
	case kind == "pull_latest" && sentence != coolifyText:
		if text = subject + " has a newer build that fixes " + problems + "."; strings.Contains(sentence, redeploy) {
			text += " " + redeploy
		}
	case kind == "update_image" && strings.HasPrefix(sentence, "Update to ") && strings.HasSuffix(sentence, "."):
		text += " " + strings.TrimSuffix(sentence, ".") + " to fix " + it + "."
	default:
		text += " " + sentence
	}
	text += note
	if eol := t.eolSentence(); eol != "" {
		text += " " + eol
	}
	return phpvalue.Trim(text)
}

// leavesOldSystem tells whether the primary action moves the image off an end-of-life system.
func (t sentences) leavesOldSystem() bool { return t.primary() != nil && t.primary().leavesEOL > 0 }

func (t sentences) eolSentence() string {
	if t.eol == nil || t.eol.Name == "" || !t.leavesOldSystem() {
		return ""
	}
	return phpvalue.Trim("It moves off "+ucfirst(t.eol.Name)+" "+t.eol.Version) + ", which no longer gets security fixes."
}

// lines are the texts under the sentence.
func (t sentences) lines() []string {
	lines := []string{}
	if t.unfixedAttacks() {
		unfixed := t.exploited
		if t.status == "update_now" {
			unfixed -= t.problems
		}
		use := plural(t.counts.kevUnfixed > 0, "are using", "are likely to use")
		switch {
		case unfixed > 1:
			lines = append(lines, fmt.Sprintf("%d more problems that attackers %s have no fix yet.", unfixed, use))
		case unfixed == 1:
			lines = append(lines, "One more problem that attackers "+use+" has no fix yet.")
		}
	}
	if t.eol != nil && t.eol.Name != "" && !(t.isUpdate(t.status) && t.leavesOldSystem()) {
		lines = append(lines, phpvalue.Trim(ucfirst(t.eol.Name)+" "+t.eol.Version)+" no longer gets security fixes.")
	}
	return lines
}

func (t sentences) attackNote() any {
	if t.status != "update_available" || t.unfixedAttacks() {
		return nil
	}
	return "No known attacks on " + plural(t.fixedByPrimary() > 1, "these problems", "this problem") + "."
}

func (t sentences) advice(noun string) any {
	if t.status != "no_fix" || t.builderImage {
		return nil
	}
	return "Until then, limit access to " + noun + plural(t.problems > 1, ", or ignore problems in unused parts.", ", or ignore the problem if the part is not used.")
}

// listed are the stored findings of the listed problems, and how many of them have a fixed package.
func (t sentences) listed() (found []finding, withFix int) {
	if t.scan == nil {
		return nil, 0
	}
	listed := map[string]bool{}
	for _, r := range t.top {
		listed[strings.ToLower(r.id)] = true
	}
	for _, f := range t.scan.findings {
		if slices.ContainsFunc(append(f.names(), f.displayID), func(name string) bool { return listed[strings.ToLower(name)] }) {
			found = append(found, f)
			if f.hasFix() {
				withFix++
			}
		}
	}
	return found, withFix
}

func (t sentences) noFixState() string {
	found, withFix := t.listed()
	many := t.problems > 1
	switch {
	case withFix == 0:
		return "No fixed version exists yet."
	case withFix < len(found):
		return "The image does not include some of the fixes yet."
	}
	if newest := t.newestImageWithout(found); newest != "" {
		return plural(many, "The fixes are", "The fix is") + " not in the newest " + newest + " image yet."
	}
	return "The image does not include " + plural(many, "the fixes", "the fix") + " yet."
}

func (s *scan) hasNewestImages() bool {
	return s.candidateStatus() == any("ok") || s.candidateStatus() == any("no_better")
}

// newestImageWithout is "mysql 8.x" when the version check found no image of the line that fixes the findings.
func (t sentences) newestImageWithout(found []finding) string {
	image, err := ParseImage(t.scan.imageRef)
	line := releaseLine(image.Tag, image.Tag)
	if err != nil || line == "" || !t.scan.hasNewestImages() {
		return ""
	}
	ids := map[string]bool{}
	for _, f := range found {
		for _, name := range f.names() {
			ids[strings.ToLower(name)] = true
		}
	}
	for _, e := range t.scan.candidateEntries() {
		if kind := get(e, "kind"); kind != any("same_tag") && kind != any("line") {
			continue
		}
		for _, id := range phpvalue.ArrayItems(get(e, "fixed_ids")) {
			if ids[strings.ToLower(apiwrite.String(id))] {
				return ""
			}
		}
	}
	return image.short() + " " + line
}

// short is the name of an image without its tag, as Docker shows it.
func (r ImageRef) short() string { return ImageRef{Name: r.Name}.String() }

var versionNumbers = regexp.MustCompile(`^[^0-9]*([0-9]+(?:\.[0-9]+)*)`)

// releaseLine is "8.x", "8.0.x" for a patch of the same minor version, or "" for a tag that is not a version.
func releaseLine(currentTag, tag string) string {
	numbers := func(tag string) []string {
		if m := versionNumbers.FindStringSubmatch(tag); m != nil {
			return strings.Split(m[1], ".")
		}
		return nil
	}
	current, candidate := numbers(currentTag), numbers(tag)
	switch {
	case candidate == nil:
		return ""
	case len(candidate) >= 3 && len(current) >= 3 && slices.Equal(current[:2], candidate[:2]) && currentTag != tag:
		return candidate[0] + "." + candidate[1] + ".x"
	}
	return candidate[0] + ".x"
}

func tagOf(ref string) string {
	image, _ := ParseImage(ref)
	return image.Tag
}

func registryName(ref string) string {
	image, err := ParseImage(ref)
	if err != nil {
		return "the registry"
	}
	switch registry := image.Registry(); registry {
	case "docker.io":
		return "Docker Hub"
	case "ghcr.io":
		return "GitHub Container Registry"
	case "quay.io":
		return "Quay"
	default:
		return registry
	}
}

// provenance tells how Coolify knows that the primary action fixes the problems, or that no fix exists. It is nil without
// something to say.
func (t sentences) provenance() any {
	if t.scan == nil || !t.isUpdate(t.status) && t.status != "no_fix" {
		return nil
	}
	if !t.isUpdate(t.status) {
		if t.builderImage {
			return nil
		}
		return t.noFixProvenance()
	}
	e := t.primary()
	if e == nil {
		return nil
	}
	scanned := func(entry any) string {
		text := "Coolify scanned it" + agoOf(get(entry, "scanned_at"), t.now) + ": it fixes these problems and adds none that attackers use."
		if added, _ := get(entry, "added").(int64); added == 1 {
			text += " It has 1 other problem that attackers are not known to use."
		} else if added > 1 {
			text += fmt.Sprintf(" It has %d other problems that attackers are not known to use.", added)
		}
		return text
	}
	switch e.Type {
	case "pull_latest", "update_image":
		lines, sameTags := t.scan.allUpdates()
		if e.Type == "pull_latest" {
			lines = sameTags
		}
		at := slices.IndexFunc(lines, func(entry any) bool { return get(entry, "ref") == any(phpvalue.OrEmpty(e.Ref)) })
		if at < 0 {
			return nil
		}
		registry, tag := registryName(t.scan.imageRef), phpvalue.OrEmpty(e.Target)
		intro := tag + " is the newest release of this line on " + registry + "."
		if e.Type == "pull_latest" {
			intro = registry + " has a newer build of " + tag + "."
		} else if line := releaseLine(tagOf(t.scan.imageRef), tag); line != "" {
			intro = tag + " is the newest " + line + " release on " + registry + "."
		}
		return intro + " " + scanned(lines[at])
	case "change_base":
		for _, entry := range phpvalue.ArrayItems(getPath(t.scan.candidates, "base", "entries")) {
			ref := apiwrite.String(get(entry, "ref"))
			if get(entry, "kind") == any("line") && get(entry, "better") == true && ref != "" && tagOf(ref) == tagOf(phpvalue.OrEmpty(e.Target)) {
				return phpvalue.OrEmpty(e.Target) + " is the newest release of your base image. " + scanned(entry)
			}
		}
	case "upgrade_package", "upgrade_in_dockerfile":
		if fixedIn := t.fixedPackage(e); phpvalue.Filled(fixedIn) && phpvalue.Filled(phpvalue.OrEmpty(e.Target)) {
			return "The advisory lists " + phpvalue.OrEmpty(e.Target) + " " + fixedIn + " as the first fixed version."
		}
	case "rebuild":
		if base := phpvalue.OrEmpty(t.scan.baseImage); phpvalue.Filled(base) {
			return "The current " + base + " image already has the fixed system packages."
		}
		return "The current base image already has the fixed system packages."
	}
	return nil
}

// fixedPackage is the highest fixed version of the findings that a package upgrade fixes.
func (t sentences) fixedPackage(e *entry) string {
	highest := ""
	for _, f := range t.scan.findings {
		if f.pkg != phpvalue.OrEmpty(e.Target) || !phpvalue.Filled(phpvalue.OrEmpty(f.fixedIn)) || !slices.ContainsFunc(e.fixedIDs, func(id string) bool { return strings.EqualFold(id, f.id) }) {
			continue
		}
		if highest == "" || phpvalue.CompareVersions(strings.TrimLeft(*f.fixedIn, "vV"), strings.TrimLeft(highest, "vV")) > 0 {
			highest = *f.fixedIn
		}
	}
	return highest
}

func (t sentences) noFixProvenance() any {
	candidates, _ := t.scan.candidates.(*phpvalue.Map)
	checkedAt, checked := candidates.Get("checked_at").(string)
	if !checked || !t.scan.hasNewestImages() {
		return nil
	}
	tag := tagOf(t.scan.imageRef)
	text := "Coolify checked " + registryName(t.scan.imageRef) + agoOf(checkedAt, t.now) + ": "
	var newer []string
	var major any
	for _, e := range t.scan.candidateEntries() {
		name := ""
		switch get(e, "kind") {
		case any("same_tag"):
			name = "a newer build of " + tag
		case any("line"):
			name = tagOf(apiwrite.String(get(e, "ref")))
		case any("major"):
			if fields, ok := e.(*phpvalue.Map); ok && major == nil && fields.Has("fixes_problems") {
				major = e
			}
			continue
		default:
			continue
		}
		if !slices.Contains(newer, name) {
			newer = append(newer, name)
		}
	}
	if line := releaseLine(tag, tag); len(newer) > 0 {
		text += andList(newer) + plural(len(newer) > 1, " are", " is") + " newer, but not better."
	} else if line == "" {
		text += "you already run the newest build of " + tag + "."
	} else {
		text += "you already run the newest " + line + " version."
	}
	if where := t.packages(); where != "" {
		text += " " + where
	}
	if major == nil {
		return text
	}
	fixed, listed := map[string]bool{}, 0
	for _, id := range phpvalue.ArrayItems(get(major, "fixed_ids")) {
		fixed[strings.ToLower(apiwrite.String(id))] = true
	}
	for _, r := range t.top {
		if fixed[strings.ToLower(r.id)] {
			listed++
		}
	}
	ref := apiwrite.String(get(major, "ref"))
	if get(major, "fixes_problems") != true || listed == 0 {
		return text + " The newest major version, " + ref + ", is not better either."
	}
	what := plural(t.problems <= 1, "it", "them")
	if listed < len(t.top) {
		what = "some of them"
	}
	return text + " " + ref + ", a new major version, fixes " + what +
		". Coolify does not change major versions for you, because they can need a data migration or code changes: read its upgrade notes first."
}

// packages tells where the problems are, and whether a fixed version of those packages exists.
func (t sentences) packages() string {
	var names []string
	for _, r := range t.top {
		if apiwrite.Bool(r.pkg) && !slices.Contains(names, r.pkg) {
			names = append(names, r.pkg)
		}
	}
	if len(names) == 0 {
		return ""
	}
	found, withFix := t.listed()
	where := plural(t.problems <= 1, "The problem is", "The problems are")
	if t.problems > int64(len(t.top)) {
		where = "The listed problems are"
	}
	where += " in " + andList(names)
	switch {
	case len(found) == 0:
		return where + "."
	case withFix == 0:
		return where + ", and no fixed version of " + plural(len(names) > 1, "them", "it") + " exists yet."
	case withFix == len(found):
		return where + ". Fixed versions exist, but the image does not include them yet."
	}
	return where + ". Some of them have a fixed version that the image does not include yet."
}
