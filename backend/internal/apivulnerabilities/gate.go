package apivulnerabilities

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
)

const gateLogLimit = 5

// GateRules are the rules of an application that can stop a deployment.
type GateRules struct {
	Mode         string // off, on or strict
	BlockOnError bool   // A scan that cannot run stops the deployment.
}

// LoadGateRules resolves the rules through the instance, the team, the main server and the application. The smallest scope wins.
func LoadGateRules(u *apiwrite.Unit, application, team int64, server *int64) (rules GateRules, err error) {
	field := func(name string) string {
		return `(SELECT ` + name + ` FROM image_scan_policies WHERE ` + name + ` IS NOT NULL AND (
 id=(SELECT id FROM image_scan_policies WHERE scope_type IS NULL ORDER BY id LIMIT 1) OR scope_type='App\Models\Team' AND scope_id=$1
 OR scope_type='App\Models\Server' AND scope_id=$2 OR scope_type='App\Models\Application' AND scope_id=$3)
 ORDER BY CASE scope_type WHEN 'App\Models\Application' THEN 0 WHEN 'App\Models\Server' THEN 1 WHEN 'App\Models\Team' THEN 2 ELSE 3 END LIMIT 1)`
	}
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE(`+field("gate_mode")+`,'off'),COALESCE(`+field("on_scan_error")+`,'deploy')='block'`, team, server, application).
		Scan(&rules.Mode, &rules.BlockOnError)
	return rules, err
}

// Baseline is what the application ran before the image of a deployment.
type Baseline struct {
	ids     map[string]bool // The problems of the image that ran before.
	missing bool            // The application was deployed before, but it has no scan to compare with.
}

const (
	applicationScans = ` FROM image_scans i LEFT JOIN application_deployment_queues q ON q.id=i.deployment_queue_id WHERE i.resource_type='App\Models\Application' AND i.resource_id=$1`
	isBlocked        = `COALESCE(q.scan_gate_result->'blocked'='true'::jsonb,false)`
)

// LoadBaseline runs before the scan, because a scan of the same image replaces the results of the running one. image is the
// ID of the new image, or empty. A Compose application compares images with the same name.
func LoadBaseline(u *apiwrite.Unit, application, deployment int64, ref, image string, isCompose bool) (Baseline, error) {
	find := func(query string, args ...any) (id int64, err error) {
		rows, err := u.Tx.QueryContext(u.Ctx, query, args...)
		if err != nil {
			return 0, err
		}
		defer rows.Close()
		for rows.Next() {
			var candidate int64
			var stored string
			if err := rows.Scan(&candidate, &stored); err != nil {
				return 0, err
			}
			if !isCompose || bareName(stored) == bareName(ref) {
				return candidate, nil
			}
		}
		return 0, rows.Err()
	}
	running, err := find(`SELECT i.id,COALESCE(i.image_ref,'')`+applicationScans+` AND i.status='completed' AND q.pull_request_id=0 AND q.status='finished'
 ORDER BY i.deployment_queue_id DESC,i.scanned_at DESC,i.id DESC`, application)
	if err != nil {
		return Baseline{}, err
	}
	b := Baseline{ids: map[string]bool{}}
	if running == 0 {
		var deployed bool
		if err := u.Tx.QueryRowContext(u.Ctx, "SELECT EXISTS(SELECT 1 FROM application_deployment_queues WHERE application_id=$1 AND pull_request_id=0 AND status='finished' AND id<>$2)",
			strconv.FormatInt(application, 10), deployment).Scan(&deployed); err != nil || !deployed {
			return b, err
		}
		blocked, err := blockedImages(u, application, deployment)
		if err != nil {
			return b, err
		}
		// An image that the gate blocked before is never its own baseline, so another try cannot pass.
		excluded := blocked
		if image != "" {
			excluded = append(slices.Clone(blocked), image)
		}
		if running, err = find(`SELECT * FROM (SELECT i.id,COALESCE(i.image_ref,'')`+applicationScans+` AND i.status='completed' AND (i.deployment_queue_id IS NULL OR q.pull_request_id=0 AND q.id<>$2)
 AND NOT `+isBlocked+` AND NOT i.image_id=ANY($3) ORDER BY i.scanned_at DESC,i.id DESC LIMIT 50) latest`, application, deployment, excluded); err != nil {
			return b, err
		}
		b.missing = running == 0 && (image == "" || !slices.Contains(blocked, image))
	}
	if running == 0 {
		return b, nil
	}
	var raw []byte
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT findings FROM image_scans WHERE id=$1", running).Scan(&raw); err != nil {
		return b, err
	}
	findings, err := readFindings(raw)
	for _, f := range findings {
		for _, id := range f.ids() {
			b.ids[id] = true
		}
	}
	return b, err
}

// blockedImages are the IDs of the images that the gate stopped in earlier deployments. The deployment keeps the ID, also
// when the scan is gone.
func blockedImages(u *apiwrite.Unit, application, deployment int64) (ids []string, err error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT q.scan_gate_result->>'image_id' FROM application_deployment_queues q WHERE q.application_id=$2 AND q.pull_request_id=0 AND q.id<>$3
 AND `+isBlocked+` AND jsonb_typeof(q.scan_gate_result->'image_id')='string'
 UNION SELECT i.image_id`+applicationScans+` AND i.image_id IS NOT NULL AND q.pull_request_id=0 AND q.id<>$3 AND `+isBlocked, application, strconv.FormatInt(application, 10), deployment)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids = []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// RanBefore tells whether a finished deployment of the application scanned the image.
func RanBefore(u *apiwrite.Unit, application int64, image string) (ran bool, err error) {
	return ran, u.Tx.QueryRowContext(u.Ctx, "SELECT EXISTS(SELECT 1"+applicationScans+" AND i.image_id=$2 AND q.status='finished')", application, image).Scan(&ran)
}

// CompletedScan is the scan of an image of the application, or 0.
func CompletedScan(u *apiwrite.Unit, application int64, image string) (id int64, err error) {
	return id, u.Tx.QueryRowContext(u.Ctx, "SELECT COALESCE(min(i.id),0)"+applicationScans+" AND i.image_id=$2 AND i.status='completed'", application, image).Scan(&id)
}

// GateCheck is one image of a deployment. Error is why no scan ran. Without an error, Scan is a completed scan.
type GateCheck struct {
	Application, Scan int64
	Rules             GateRules
	Baseline          Baseline
	Error             string
	Context           *apiwrite.Map
}

// GateResult is the decision of the scan gate.
type GateResult struct {
	Blocked, Ran bool
	Error        string
	Headline     string
	Stored       *apiwrite.Map // For scan_gate_result.
	Log          []string
}

// Rank orders the results of the images of one deployment: blocked, then an error, then a pass.
func (r GateResult) Rank() int {
	switch {
	case r.Blocked:
		return 2
	case r.Error != "":
		return 1
	}
	return 0
}

type gateProblem struct {
	finding
	exploit string
}

func (p gateProblem) stored() any {
	var score, fixed, signal any
	if p.cvss != nil {
		score = *p.cvss
	}
	if p.fixedIn != nil {
		fixed = cleanText(*p.fixedIn, 100)
	}
	if p.exploit != "" {
		signal = p.exploit
	}
	return apiwrite.M("id", cleanText(p.id, 128), "display_id", cleanText(p.displayID, 128), "severity", apiwrite.Lower(cleanText(p.severity, 16)), "score", score,
		"package", cleanText(p.pkg, 200), "version", cleanText(p.version, 100), "fixed_in", fixed, "kev", p.kev, "signal", signal)
}

// line is one problem in the log of the deployment. note replaces what the problem says about itself.
func (p gateProblem) line(note string) string {
	switch {
	case note != "":
	case p.exploit == "exploited":
		note = "used by attackers"
	case p.exploit == "likely":
		note = "likely to be exploited"
	case !apiwrite.Blank(cleanText(deref(p.fixedIn), 100)):
		note = "fixed in " + cleanText(deref(p.fixedIn), 100)
	}
	score := ""
	if p.cvss != nil {
		score = strconv.FormatFloat(roundTenth(*p.cvss), 'f', 1, 64) + " "
	}
	return strings.TrimRight("  "+cleanText(p.displayID, 128)+"  "+score+upperFirst(apiwrite.Lower(cleanText(p.severity, 16)))+"  "+cleanText(p.pkg, 200)+" "+cleanText(p.version, 100)+"  "+note, " \t\n\r\x00\v")
}

func roundTenth(value float64) float64 {
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(value*10, 'f', 6, 64), 64)
	return float64(int64(rounded+.5)) / 10
}

func upperFirst(text string) string {
	if text != "" && text[0] >= 'a' && text[0] <= 'z' {
		return string(text[0]-'a'+'A') + text[1:]
	}
	return text
}

// cleanText is ScannerText::clean().
func cleanText(text string, limit int) string {
	runes := []rune(controls.ReplaceAllString(text, ""))
	return string(runes[:min(len(runes), limit)])
}

func sortProblems(list []gateProblem) {
	signal := func(p gateProblem) int { return slices.Index([]string{"", "likely", "exploited"}, p.exploit) }
	score := func(p gateProblem) float64 {
		if p.cvss == nil {
			return -1
		}
		return *p.cvss
	}
	severity := func(p gateProblem) int {
		return max(0, slices.Index([]string{"", "high", "critical"}, apiwrite.Lower(cleanText(p.severity, 16))))
	}
	slices.SortStableFunc(list, func(a, b gateProblem) int {
		return cmp.Or(cmp.Compare(signal(b), signal(a)), cmp.Compare(score(b), score(a)), cmp.Compare(severity(b), severity(a)))
	})
}

func problemCount(count int) string {
	if count > 1 {
		return strconv.Itoa(count) + " security problems"
	}
	return "a security problem"
}

func attackers(problems []gateProblem) string {
	if slices.ContainsFunc(problems, func(p gateProblem) bool { return p.exploit == "exploited" }) {
		return "attackers are using"
	}
	return "attackers are likely to use"
}

func problemLines(list []gateProblem, note string) (lines []string) {
	for _, p := range list[:min(len(list), gateLogLimit)] {
		lines = append(lines, p.line(note))
	}
	if more := len(list) - gateLogLimit; more > 0 {
		lines = append(lines, "  and "+strconv.Itoa(more)+" more")
	}
	return lines
}

// CheckGate is SecurityGate::evaluate(). The mode on blocks a problem that attackers use and that the running image does not
// have. The mode strict blocks every relevant problem that has a fix or that attackers use, and a distribution without support.
func CheckGate(u *apiwrite.Unit, c GateCheck) (GateResult, error) {
	l := newLoader(u)
	r, o, err := l.owner("Application", c.Application)
	if err != nil {
		return GateResult{}, err
	}
	if o == nil {
		return GateResult{}, errors.New("the application of the scan gate does not exist")
	}
	var s *scan
	if c.Error == "" {
		if s, _, err = readScan(u.Tx.QueryRowContext(u.Ctx, scanColumns+scanDetails+" FROM image_scans i"+scanJoins+" WHERE i.id=$1", c.Scan)); errors.Is(err, sql.ErrNoRows) {
			c.Error = "unknown"
		} else if err != nil {
			return GateResult{}, err
		} else if s.owner = o; s.truncated() {
			// The part that was cut can have a problem that blocks.
			c.Error = "truncated"
		}
	}
	rules, err := l.relevance(r, o)
	if err != nil {
		return GateResult{}, err
	}
	if c.Error != "" {
		result := GateResult{Blocked: c.Rules.BlockOnError, Error: c.Error, Headline: "Scan skipped: " + ErrorMessage(c.Error, c.Context)}
		if result.Blocked {
			result.Headline = "Deploy blocked: " + ErrorMessage(c.Error, c.Context)
		}
		result.Log = []string{result.Headline}
		result.Stored = storedGate(result, c, result.Headline, nil, nil, 0)
		if result.Blocked && s != nil {
			err = l.addAction(result.Stored, s, rules)
		}
		return result, err
	}
	var blocking, carried []gateProblem
	seen, strict := map[string]bool{}, c.Rules.Mode == "strict"
	for _, f := range s.findings {
		key := strings.ToLower(f.id)
		if seen[key] || !rules.relevant(f) {
			continue
		}
		seen[key] = true
		p := gateProblem{f, f.signal()}
		switch {
		case strict:
			if p.exploit != "" || f.hasFix() {
				blocking = append(blocking, p)
			}
		case p.exploit == "":
		case c.Baseline.missing || slices.ContainsFunc(f.ids(), func(id string) bool { return c.Baseline.ids[id] }):
			carried = append(carried, p)
		default:
			blocking = append(blocking, p)
		}
	}
	sortProblems(blocking)
	sortProblems(carried)
	oldSystem := ""
	if distro := get(s.summary, "eol_distro"); strict && isArray(distro) {
		text := func(key string, limit int) string { return cleanText(apiwrite.String(get(distro, key)), limit) }
		oldSystem = "  " + strings.Trim("This image uses "+upperFirst(text("name", 64))+" "+text("version", 32), " \t\n\r\x00\v") + ", which no longer gets security fixes."
	}
	result := GateResult{Ran: true, Blocked: len(blocking) > 0 || oldSystem != ""}
	count := len(blocking)
	if oldSystem != "" {
		count++
	}
	plain := ""
	if result.Blocked {
		result.Headline, plain = gateHeadline(blocking, count)
		result.Log = append([]string{result.Headline}, problemLines(blocking, "")...)
		if oldSystem != "" {
			result.Log = append(result.Log, oldSystem)
		}
		result.Log = append(result.Log, "See the Security page for all problems.")
	} else {
		result.Log = []string{"Image scan: passed."}
	}
	c.Baseline.missing = c.Baseline.missing && !strict
	prefix, note := "Already in the running image: ", "already running"
	if c.Baseline.missing {
		result.Log = append(result.Log, "Coolify has no earlier scan of this app to compare with. This deploy becomes the baseline.")
		prefix, note = "This image has ", ""
	}
	if len(carried) > 0 {
		result.Log = append(append(result.Log, prefix+problemCount(len(carried))+" that "+attackers(carried)+"."), problemLines(carried, note)...)
	}
	result.Stored = storedGate(result, c, plain, blocking, carried, count)
	if result.Blocked {
		if err := l.addAction(result.Stored, s, rules); err != nil {
			return GateResult{}, err
		}
	}
	return result, nil
}

// gateHeadline gives the text with the number of problems, and the one for chats.
func gateHeadline(blocking []gateProblem, count int) (counted, plain string) {
	used := slices.DeleteFunc(slices.Clone(blocking), func(p gateProblem) bool { return p.exploit == "" })
	if len(used) > 0 {
		return "Deploy blocked: this image has " + problemCount(len(used)) + " that " + attackers(used) + ".", "Deploy blocked: this image has security problems that " + attackers(used) + "."
	}
	needs := "need"
	if count == 1 {
		needs = "needs"
	}
	return "Deploy blocked: this image has " + problemCount(count) + " that " + needs + " a security update.", "Deploy blocked: this image needs a security update."
}

func storedGate(r GateResult, c GateCheck, plain string, blocking, carried []gateProblem, count int) *apiwrite.Map {
	rows := func(list []gateProblem) any {
		out := []any{}
		for _, p := range list[:min(len(list), gateLogLimit)] {
			out = append(out, p.stored())
		}
		return out
	}
	var code any
	if r.Error != "" {
		code = r.Error
	}
	return apiwrite.M("blocked", r.Blocked, "scan_ran", r.Ran, "error", code, "mode", c.Rules.Mode, "count", int64(count), "headline", r.Headline, "headline_plain", plain,
		"top", rows(blocking), "carried", rows(carried), "carried_count", int64(len(carried)), "baseline_missing", c.Baseline.missing && r.Error == "")
}

// addAction stores the action that fixes a blocked image.
func (l *loader) addAction(stored *apiwrite.Map, s *scan, rules relevance) error {
	security, err := l.scanSecurity(s, rules)
	if err != nil || len(security.entries) == 0 {
		return err
	}
	buttons, err := l.buttons(s)
	if err != nil {
		return err
	}
	first := security.entries[0]
	stored.Set("action", apiwrite.M("sentence", first.Sentence, "button", slices.Contains(buttons, first.Type)))
	return nil
}

// GateAction is the sentence of SecurityCard::gateAction() for a blocked deployment that stored no action: the most
// urgent action of its scans, or the one of the application without a scan. It is "" without an action.
func GateAction(u *apiwrite.Unit, application, deployment int64) (string, error) {
	rows, err := u.List("image_scan", "id", "resource_type=$1 AND resource_id=$2 AND deployment_queue_id=$3 AND status='completed'", morph+"Application", application, deployment)
	if err != nil {
		return "", err
	}
	l := newLoader(u)
	if len(rows) == 0 {
		r, o, err := l.owner("Application", application)
		if o == nil || err != nil {
			return "", err
		}
		if err := l.owners([]*resource{r}, false); err != nil {
			return "", err
		}
		status, _, _, err := l.stored(r)
		if err != nil || len(status.entries) == 0 {
			return "", err
		}
		return status.entries[0].Sentence, nil
	}
	var best *entry
	rank := func(e *entry) []int64 { return []int64{e.signal, e.critical + e.high, e.medium} }
	for _, row := range rows {
		r, s, err := l.scan(row.ID())
		if err != nil {
			return "", err
		}
		if s == nil {
			continue
		}
		rules, err := l.relevance(r, s.owner)
		if err != nil {
			return "", err
		}
		status, err := l.scanSecurity(s, rules)
		if err != nil {
			return "", err
		}
		if len(status.entries) > 0 && (best == nil || slices.Compare(rank(&status.entries[0]), rank(best)) > 0) {
			best = &status.entries[0]
		}
	}
	if best == nil {
		return "", nil
	}
	return best.Sentence, nil
}
