// Package changelog has the "What's new" dialog and the announcement of the shell.
package changelog

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/markdown"
	"app/internal/phpserialize"
	"app/internal/webauth"
	"app/internal/webshell"
)

// The options of config/markdown.php, which are a part of the cache key.
const markdownOptions = `{"theme":"github-light","render_anchors":true,"commonmark_options":[]}`

// changeHTML is the HTML of an entry. PHP keeps the HTML that it renders in the cache for ever.
func changeHTML(c *webauth.Context, text string) (string, error) {
	sum := md5.Sum([]byte("markdown" + text + markdownOptions))
	cached, err := c.App.Cached(c, hex.EncodeToString(sum[:]))
	if err != nil {
		return "", err
	}
	if value, err := phpserialize.Parse(cached); err == nil {
		if html, ok := value.Str(); ok {
			return styled(html), nil
		}
	}
	return styled(markdown.RenderPage(text)), nil
}

var (
	plainURL = regexp.MustCompile(`https?://[^\s<>"]+`)
	styles   = []struct {
		tag   *regexp.Regexp
		class string
	}{
		{regexp.MustCompile(`<h1[^>]*>`), `<h1 class="text-xl font-bold dark:text-white mb-2">`},
		{regexp.MustCompile(`<h2[^>]*>`), `<h2 class="text-lg font-semibold dark:text-white mb-2">`},
		{regexp.MustCompile(`<h3[^>]*>`), `<h3 class="text-md font-semibold dark:text-white mb-1">`},
		{regexp.MustCompile(`<p[^>]*>`), `<p class="mb-2 dark:text-neutral-300">`},
		{regexp.MustCompile(`<ul[^>]*>`), `<ul class="mb-2 ml-4 list-disc">`},
		{regexp.MustCompile(`<ol[^>]*>`), `<ol class="mb-2 ml-4 list-decimal">`},
		{regexp.MustCompile(`<li[^>]*>`), `<li class="dark:text-neutral-300">`},
		{regexp.MustCompile(`<pre[^>]*>`), `<pre class="bg-gray-100 dark:bg-coolgray-300 p-2 rounded text-sm overflow-x-auto my-2">`},
		{regexp.MustCompile(`<code[^>]*>`), `<code class="bg-gray-100 dark:bg-coolgray-300 px-1 py-0.5 rounded text-sm">`},
		{regexp.MustCompile(`<a([^>]*)>`), `<a$1 class="text-blue-500 hover:text-blue-600 underline" target="_blank" rel="noopener">`},
	}
	emphasis = []struct {
		tag   *regexp.Regexp
		class string
	}{
		{regexp.MustCompile(`<strong[^>]*>`), `<strong class="font-semibold dark:text-white">`},
		{regexp.MustCompile(`<em[^>]*>`), `<em class="italic dark:text-neutral-300">`},
	}
)

// styled is ChangelogService::applyCustomStyling().
func styled(html string) string {
	for _, style := range styles {
		html = style.tag.ReplaceAllString(html, style.class)
	}
	html = linked(html)
	for _, style := range emphasis {
		html = style.tag.ReplaceAllString(html, style.class)
	}
	return html
}

// linked makes links of the URLs that are in no attribute and in no link.
func linked(html string) string {
	var out strings.Builder
	at := 0
	for at < len(html) {
		found := plainURL.FindStringIndex(html[at:])
		if found == nil {
			break
		}
		start, end := at+found[0], at+found[1]
		before, inLink := html[:start], false
		if next := strings.IndexByte(html[end:], '<'); next >= 0 {
			inLink = strings.HasPrefix(html[end+next:], "</a>")
		}
		attribute := slices.ContainsFunc([]string{`href="`, `href='`, `src="`, `src='`, ">", "/"}, func(text string) bool { return strings.HasSuffix(before, text) })
		if attribute || inLink {
			out.WriteString(html[at : start+1])
			at = start + 1
			continue
		}
		url := html[start:end]
		out.WriteString(html[at:start] + `<a href="` + url + `" class="text-blue-500 hover:text-blue-600 underline" target="_blank" rel="noopener">` + url + `</a>`)
		at = end
	}
	return out.String() + html[at:]
}

func readTags(c *webauth.Context) (map[string]bool, error) {
	tags := map[string]bool{}
	return tags, webshell.Rows(c, `SELECT release_tag FROM user_changelog_reads WHERE user_id=$1`, func(row *sql.Rows) error {
		var tag string
		err := row.Scan(&tag)
		tags[tag] = true
		return err
	}, c.User.ID)
}

func publishedAt(item webshell.Entry) time.Time {
	at, _ := time.Parse(time.RFC3339, item.Published)
	return at
}

// newest is ChangelogService::getEntries().
func newest(c *webauth.Context) []webshell.Entry {
	list := (webshell.Shell{Files: webshell.Directories}).Entries(c.App.Now())
	slices.SortStableFunc(list, func(a, b webshell.Entry) int { return publishedAt(b).Compare(publishedAt(a)) })
	return list
}

// Index has the unread entries first, then the newest ones.
func Index(c *webauth.Context) (*webauth.Response, error) {
	read, err := readTags(c)
	if err != nil {
		return nil, err
	}
	type shown struct {
		webshell.Entry
		html string
	}
	list := []shown{}
	for _, item := range newest(c) {
		html, err := changeHTML(c, item.Content)
		if err != nil {
			return nil, err
		}
		list = append(list, shown{item, html})
	}
	slices.SortStableFunc(list, func(a, b shown) int {
		if read[a.Tag] != read[b.Tag] {
			if read[a.Tag] {
				return 1
			}
			return -1
		}
		return 0
	})
	entries := []inertia.Props{}
	for _, item := range list {
		entries = append(entries, inertia.P("tag_name", item.Tag, "title", item.Title, "content", item.Content,
			"published_at", publishedAt(item.Entry).UTC().Format("2006-01-02T15:04:05.000000Z"), "content_html", item.html, "is_read", read[item.Tag]))
	}
	unread, err := (webshell.Shell{Files: webshell.Directories}).UnreadChanges(c)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("entries", entries, "unreadCount", unread, "currentVersion", "v"+c.App.Version, "canFetch", c.App.Env == "local"))
}

// markRead is UserChangelogRead::markAsRead().
func markRead(c *webauth.Context, tags ...string) error {
	return c.Write(func(u *apiwrite.Unit) error {
		for _, tag := range tags {
			read, err := u.Load("user_changelog_read", "user_id=$1 AND release_tag=$2", c.User.ID, tag)
			if err == nil && read == nil {
				_, err = u.Create("user_changelog_read", apiwrite.M("user_id", c.User.ID, "release_tag", tag, "read_at", u.Now()))
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func unreadAfter(c *webauth.Context, tags ...string) (*webauth.Response, error) {
	if err := markRead(c, tags...); err != nil {
		return nil, err
	}
	key := c.App.CachePrefix + "user_unread_changelog_count_" + strconv.FormatInt(c.User.ID, 10)
	if err := c.App.Redis.Del(c, key).Err(); err != nil {
		return nil, err
	}
	unread, err := (webshell.Shell{Files: webshell.Directories}).UnreadChanges(c)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("unreadCount", unread))
}

func Read(c *webauth.Context) (*webauth.Response, error) {
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("identifier", "required|string|max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return unreadAfter(c, form.Text("identifier"))
}

func ReadAll(c *webauth.Context) (*webauth.Response, error) {
	var tags []string
	for _, item := range newest(c) {
		tags = append(tags, item.Tag)
	}
	return unreadAfter(c, tags...)
}

func DismissAnnouncement(c *webauth.Context) (*webauth.Response, error) {
	if _, ok := c.App.Table.Announcements[c.App.Version]; ok {
		if err := markRead(c, "announcement:"+c.App.Version); err != nil {
			return nil, err
		}
	}
	return c.Empty(http.StatusNoContent), nil
}

func Fetch(c *webauth.Context) (*webauth.Response, error) {
	if c.App.Env != "local" {
		return c.Empty(http.StatusNoContent), nil
	}
	if err := webshell.Jobs(c).Queue.Push(c, handoff.Job{Class: `App\Jobs\PullChangelog`}); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Changelog fetch initiated! Check back in a few moments.")))
}
