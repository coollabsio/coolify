package notify

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
)

func init() { class(`ImageScan\VulnerabilityDigest`, vulnerabilityDigest) }

var (
	cveID  = regexp.MustCompile(`^CVE-[A-Za-z0-9._:-]{0,60}$`)
	ghsaID = regexp.MustCompile(`^GHSA-[A-Za-z0-9._:-]{0,59}$`)
)

// shorten is NotificationText::limit().
func shorten(value string, most int) string {
	value = plainText(value)
	if utf8.RuneCountInString(value) > most {
		return strings.TrimRight(clip(value, most-1), " \t\n\r\x00\x0B") + "…"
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
	severity := ucfirst(strings.ToLower(plainText(text("severity"))))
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
	const title, button = "Daily security digest", "Open security status"
	digest, page := b.data("digest"), strings.TrimRight(b.base, "/")+"/dashboard/vulnerabilities"
	n := &Notification{event: "image_vulnerabilities", thread: "image_vulnerabilities", about: &subject{Record: b.notified}}

	resources, ignores, servers := items(digest.Get("resources")), items(digest.Get("ignores")), items(digest.Get("servers"))
	budget := 10 // Vulnerability IDs in one email.
	var mailResources []digestResource
	hookResources, hookServers := []any{}, []any{}
	for _, item := range resources {
		r := item.(*apiwrite.Map)
		text := func(key string) string { return apiwrite.String(r.Get(key)) }
		row := digestResource{Name: markdownEscape(text("name")), URL: text("url"), Summary: markdownEscape(digestSentence(r))}
		why := items(r.Get("why"))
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
	return shorten(trim(apiwrite.String(resource.Get("badge"))+". "+apiwrite.String(resource.Get("action"))), 500)
}
