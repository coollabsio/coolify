package notify

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/vulnerabilities"
)

const openSecurity = "Open security status"

func init() {
	class(`ImageScan\ExploitedProblemFound`, exploitedProblemFound)
	class(`ImageScan\VulnerabilityDigest`, vulnerabilityDigest)
}

var (
	cveID  = regexp.MustCompile(`^CVE-[A-Za-z0-9._:-]{0,60}$`)
	ghsaID = regexp.MustCompile(`^GHSA-[A-Za-z0-9._:-]{0,59}$`)
)

// shorten is NotificationText::limit().
func shorten(value string, most int) string {
	value = plainText(value)
	if utf8.RuneCountInString(value) > most {
		return phpvalue.TrimRight(clip(value, most-1)) + "…"
	}
	return value
}

// fitLines keeps the lines that fit in the budget of characters, then "And N more.".
func fitLines(lines []string, budget int) string {
	var kept []string
	used := 0
	for i, line := range lines {
		length, reserve := utf8.RuneCountInString(line), 0
		if len(kept) > 0 {
			length++
		}
		if rest := len(lines) - i - 1; rest > 0 {
			reserve = len(sprint("\nAnd %d more.", rest))
		}
		if used+length+reserve > budget {
			break
		}
		kept, used = append(kept, line), used+length
	}
	if more := len(lines) - len(kept); more > 0 {
		kept = append(kept, sprint("And %d more.", more))
	}
	return strings.Join(kept, "\n")
}

// reason is one problem of a resource as Markdown.
func reason(entry *apiwrite.Map) string {
	text := func(key string) string { return apiwrite.String(entry.Get(key)) }
	id := text("display_id")
	reference := markdownEscape(id)
	switch {
	case cveID.MatchString(id):
		reference = "[" + reference + "](https://nvd.nist.gov/vuln/detail/" + id + ")"
	case ghsaID.MatchString(id):
		reference = "[" + reference + "](https://github.com/advisories/" + id + ")"
	}
	severity := phpvalue.UCFirst(strings.ToLower(plainText(text("severity"))))
	if score := entry.Get("score"); score != nil {
		var number float64
		_, _ = fmt.Sscan(apiwrite.String(score), &number)
		severity = sprint("%.1f ", number) + severity
	}
	label := map[string]string{"exploited": " Used by attackers.", "likely": " Likely to be exploited."}[text("signal")]
	return markdownEscape(shorten(text("title"), 200)) + " (" + reference + ", " + markdownEscape(severity) + ")." + label
}

type (
	digestResource struct {
		Name, URL, Summary string
		Why                []string
	}
	digestIgnore struct{ Subject, Resource, ExpiresAt string }
)

func vulnerabilityDigest(b *builder) *Notification {
	const title, button = "Daily security digest", openSecurity
	digest, page := b.data("digest"), strings.TrimRight(b.base, "/")+"/dashboard/vulnerabilities"
	n := &Notification{event: "image_vulnerabilities", thread: "image_vulnerabilities", about: &subject{Record: b.notified}}

	resources, ignores, servers := phpvalue.Items(digest.Get("resources")), phpvalue.Items(digest.Get("ignores")), phpvalue.Items(digest.Get("servers"))
	budget := 10 // Vulnerability IDs in one email.
	var mailResources []digestResource
	hookResources, hookServers := []any{}, []any{}
	for _, item := range resources {
		r := item.(*apiwrite.Map)
		text := func(key string) string { return apiwrite.String(r.Get(key)) }
		row := digestResource{Name: markdownEscape(text("name")), URL: text("url"), Summary: markdownEscape(digestSentence(r))}
		why := phpvalue.Items(r.Get("why"))
		why = why[:min(len(why), max(0, budget))]
		budget -= len(why)
		for _, entry := range why {
			row.Why = append(row.Why, reason(entry.(*apiwrite.Map)))
		}
		mailResources = append(mailResources, row)
		hookResources = append(hookResources, apiwrite.M("name", r.Get("name"), "uuid", r.Get("uuid"), "url", r.Get("url"), "status", r.Get("status"), "action", r.Get("action")))
	}
	var mailIgnores []digestIgnore
	for _, item := range ignores {
		i := item.(*apiwrite.Map)
		id, name := i.Get("id"), i.Get("package")
		if id != nil && budget > 0 {
			budget--
		} else if id != nil {
			id = "A vulnerability"
		}
		subject := apiwrite.String(id)
		switch {
		case id != nil && name != nil:
			subject += " in " + apiwrite.String(name)
		case id == nil:
			subject = "Package " + apiwrite.String(name)
		}
		mailIgnores = append(mailIgnores, digestIgnore{markdownEscape(subject), markdownEscape(apiwrite.String(i.Get("resource"))), apiwrite.String(i.Get("expires_at"))})
	}
	var mailServers []namedURL
	for _, item := range servers {
		s := item.(*apiwrite.Map)
		mailServers = append(mailServers, namedURL{markdownEscape(apiwrite.String(s.Get("name"))), apiwrite.String(s.Get("url"))})
		hookServers = append(hookServers, apiwrite.M("name", s.Get("name"), "url", s.Get("url")))
	}

	// lines is chatLines(): linked formats the name and the URL of a resource.
	lines := func(escape func(string) string, linked func(name, url string) string, after bool, budget int) string {
		var out []string
		for _, item := range resources {
			r := item.(*apiwrite.Map)
			name, url := escape(shorten(apiwrite.String(r.Get("name")), 100)), ""
			if r.Get("url") != nil {
				url = apiwrite.String(r.Get("url"))
				if linked != nil {
					name = linked(name, url)
				}
			}
			line := "• " + name + ": " + escape(digestSentence(r))
			if after && r.Get("url") != nil {
				line += "\n  " + url
			}
			out = append(out, line)
		}
		if len(ignores) == 1 {
			out = append(out, "An ignore ends within 7 days.")
		} else if len(ignores) > 1 {
			out = append(out, "Some ignores end within 7 days.")
		}
		for _, item := range servers {
			out = append(out, escape("Image scans failed for 2 days on "+shorten(apiwrite.String(item.(*apiwrite.Map).Get("name")), 100)+"."))
		}
		return fitLines(out, budget)
	}
	size := utf8.RuneCountInString
	discordEnd, slackEnd, prefix := "\n\n["+button+"]("+page+")", "\n\n<"+page+"|"+button+">", "Coolify: "+title+"\n\n"
	plain := lines(plainText, nil, false, 1000)
	n.alert(DiscordWarning,
		title, lines(discordEscape, func(name, url string) string { return "[" + name + "](" + url + ")" }, false, 4096-size(discordEnd))+discordEnd,
		title, lines(slackEscape, func(name, url string) string { return "<" + url + "|" + name + ">" }, false, 3000-size(slackEnd))+slackEnd)
	n.cards(title, "warning", lines(htmlEscape, func(name, url string) string { return "<a href='" + htmlEscape(url) + "'>" + name + "</a>" }, false,
		1024-size("&nbsp;<a href='"+page+"'>"+button+"</a>")), plain, link(button, page))
	n.telegram = prefix + lines(plainText, nil, true, 4096-size(prefix))
	n.webhook = apiwrite.M("success", false, "message", title, "event", "image_vulnerabilities_digest", "url", page, "resources", hookResources,
		"ignores_ending", len(ignores) > 0, "servers_failing", hookServers)
	n.mail = email("Coolify: "+title, "image-vulnerabilities", "intro", "Changes in the security status of your resources since the last digest.",
		"resources", mailResources, "ignores", mailIgnores, "servers", mailServers, "url", page)
	return n
}

func digestSentence(resource *apiwrite.Map) string {
	return shorten(phpvalue.Trim(apiwrite.String(resource.Get("badge"))+". "+apiwrite.String(resource.Get("action"))), 500)
}

// exploitedAction is the plain sentence that fixes the most of the problems, or nil.
func exploitedAction(problems []any) any {
	order := []string{"update_image", "pull_latest", "change_base", "rebuild", "upgrade_in_dockerfile", "upgrade_package", "rebuild_in_ci"}
	type tally struct {
		sentence     string
		count, order int
	}
	var all []tally
	for _, item := range problems {
		action, _ := item.(*apiwrite.Map).Get("action").(*apiwrite.Map)
		if action == nil || apiwrite.String(action.Get("sentence")) == "" {
			continue
		}
		sentence := apiwrite.String(action.Get("sentence"))
		i := slices.IndexFunc(all, func(t tally) bool { return t.sentence == sentence })
		if i < 0 {
			i = len(all)
			all = append(all, tally{sentence: sentence, order: slices.Index(order, apiwrite.String(action.Get("type")))})
		}
		all[i].count++
	}
	if len(all) == 0 {
		return nil
	}
	return plainText(slices.MinFunc(all, func(a, b tally) int { return cmp.Or(b.count-a.count, a.order-b.order) }).sentence)
}

// exploitedProblems are the values that PHP keeps in the queued notification.
type exploitedProblems struct {
	Name       string          `json:"resourceName"`
	UUID       string          `json:"resourceUuid"`
	URL        string          `json:"url"`
	Count      int             `json:"count"`
	Exploited  bool            `json:"exploited"`
	Action     any             `json:"action"` // The sentence, or nil.
	Incomplete bool            `json:"checkIncomplete"`
	Why        json.RawMessage `json:"why"`
	why        []any
}

func (b *builder) exploitedProblems() (p exploitedProblems) {
	if b.read("stored", &p) { // A notification that waited in Horizon.
		decoded, err := apiwrite.Decode(p.Why)
		check(err)
		p.why = phpvalue.Items(decoded)
		return p
	}
	var ref handoff.ModelRef
	b.read("owner", &ref)
	owner, err := vulnerabilities.LoadOwner(b.Unit, ref.Model, ref.ID)
	check(err)
	if owner == nil {
		check(live.ErrMissingModel)
	}
	var raw json.RawMessage
	b.read("problems", &raw)
	decoded, err := apiwrite.Decode(raw)
	check(err)
	problems := phpvalue.Items(decoded)
	findings := make([]any, len(problems))
	for i, item := range problems {
		problem := item.(*apiwrite.Map)
		findings[i] = problem.Get("finding")
		p.Incomplete = p.Incomplete || apiwrite.Bool(problem.Get("incomplete"))
	}
	p.why, p.Exploited = vulnerabilities.AlertReasons(findings, 10)
	p.Name, p.UUID, p.URL = owner.Page.Name, owner.Page.UUID, strings.TrimRight(b.base, "/")+owner.Page.Path()
	p.Count, p.Action = len(problems), exploitedAction(problems)
	return p
}

func exploitedProblemFound(b *builder) *Notification {
	page := b.exploitedProblems()
	action, incomplete, exploited, url := page.Action, page.Incomplete, page.Exploited, page.URL

	title, status := "No fix yet", "no_fix"
	if action != nil {
		title, status = "Update now", "update_now"
	} else if incomplete {
		title, status = "Check needed", "check_needed"
	}
	sentence := func(count string) string {
		use := "are likely to use"
		if exploited {
			use = "are using"
		}
		text := count + " that attackers " + use
		switch {
		case action != nil:
			return text + ". " + action.(string)
		case incomplete:
			return text + ". Coolify could not check for a fixed version yet."
		}
		return text + ", and no fixed version exists yet."
	}
	short, long := sentence("problems"), sentence(sprint("%d problems", page.Count))
	if page.Count == 1 {
		short, long = sentence("a problem"), sentence("1 problem")
	}
	size := utf8.RuneCountInString
	// fit takes the longest name and sentence that fit in the budget of characters.
	fit := func(budget int, build func(name, text string) string) (text string) {
		for _, most := range [][2]int{{100, 600}, {60, 200}, {30, 80}} {
			if text = build(shorten(page.Name, most[0]), shorten(short, most[1])); size(text) <= budget {
				break
			}
		}
		return text
	}
	plain := fit(1000, func(name, text string) string { return plainText(name) + ": " + plainText(text) })

	n := &Notification{event: "image_vulnerabilities", thread: "image_vulnerabilities", about: &subject{Record: b.notified}}
	n.alert(DiscordError,
		title, fit(4096, func(name, text string) string {
			return "[" + discordEscape(name) + "](" + url + "): " + discordEscape(text)
		}),
		title, fit(3000, func(name, text string) string { return "<" + url + "|" + slackEscape(name) + ">: " + slackEscape(text) }))
	n.discord.Critical = true
	n.cards(title, "error", fit(1024-size("&nbsp;<a href='"+url+"'>"+openSecurity+"</a>"), func(name, text string) string { return htmlEscape(name) + ": " + htmlEscape(text) }), plain, link(openSecurity, url))
	n.telegram = fit(4096, func(name, text string) string { return "Coolify: " + title + "\n\n" + name + ": " + text })
	n.webhook = apiwrite.M("success", false, "message", title, "event", "image_exploited_problem", "resource_name", page.Name, "resource_uuid", page.UUID,
		"url", url, "status", status, "text", plainText(page.Name)+": "+short, "action", action)
	row := digestResource{Name: markdownEscape(page.Name), URL: url, Summary: markdownEscape(phpvalue.UCFirst(long))}
	for _, entry := range page.why {
		row.Why = append(row.Why, reason(entry.(*apiwrite.Map)))
	}
	n.mail = email("Coolify: "+title+": "+plainText(page.Name), "image-vulnerabilities", "intro", "A new check found security problems that attackers are using or are likely to use.",
		"resources", []digestResource{row}, "ignores", []digestIgnore(nil), "servers", []namedURL(nil), "url", url)
	return n
}
