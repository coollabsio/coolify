package webshell

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"

	"app/internal/inertia"
	"app/internal/webauth"
)

// root.html is the output of resources/views/inertia.blade.php with {{markers}}. The comparison test writes it.
//
//go:embed root.html
var rootHTML string

type document struct{ css, app, hot string }

type chunk struct {
	File, Src string
	CSS       []string
	Imports   []string
}

// tags returns the tags of the two @vite calls.
func (d *document) tags() (css, app string, err error) {
	if d.hot != "" {
		if server, err := os.ReadFile(d.hot); err == nil {
			url := Escape(strings.TrimRight(string(server), " \t\r\n"))
			client := `<script type="module" src="` + url + `/@vite/client"></script>`
			return client + `<link rel="stylesheet" href="` + url + `/resources/css/app.css" />`,
				client + `<script type="module" src="` + url + `/resources/js/inertia/app.ts"></script>`, nil
		}
	}
	if d.app == "" {
		return "", "", errors.New("the Vite dev server does not run, and public/build/manifest.json is missing")
	}
	return d.css, d.app, nil
}

// NewDocument makes the tags of the two @vite calls. {{root}} stands for the URL of the instance. A development instance also
// gives the path of public/hot. While Vite runs, this file has the URL of its dev server, and no build is necessary.
func NewDocument(manifest []byte, hot string) (*document, error) {
	if hot != "" && manifest == nil {
		return &document{hot: hot}, nil
	}
	var chunks map[string]chunk
	if err := json.Unmarshal(manifest, &chunks); err != nil {
		return nil, errors.New("public/build/manifest.json is not valid")
	}
	css, err := viteTags(chunks, "resources/css/app.css")
	if err != nil {
		return nil, err
	}
	app, err := viteTags(chunks, "resources/js/inertia/app.ts")
	return &document{css, app, hot}, err
}

func viteTags(chunks map[string]chunk, entry string) (string, error) {
	start, ok := chunks[entry]
	if !ok {
		return "", errors.New("the frontend build has no " + entry)
	}
	var styles, scripts, sheets, tags []string
	seen := map[string]bool{}
	add := func(file string) {
		if seen[file] {
			return
		}
		seen[file] = true
		url := "{{root}}/build/" + Escape(file)
		if strings.HasSuffix(file, ".css") {
			styles = append(styles, `<link rel="preload" as="style" href="`+url+`" />`)
			sheets = append(sheets, `<link rel="stylesheet" href="`+url+`" data-navigate-track="reload" />`)
			return
		}
		scripts = append(scripts, `<link rel="modulepreload" as="script" href="`+url+`" />`)
		if file == start.File {
			tags = append(tags, `<script type="module" src="`+url+`" data-navigate-track="reload"></script>`)
		}
	}
	add(start.File)
	visited := map[string]bool{}
	var walk func(names []string)
	walk = func(names []string) {
		for _, name := range names {
			if visited[name] {
				continue
			}
			visited[name] = true
			c := chunks[name]
			add(c.File)
			walk(c.Imports)
			for _, file := range c.CSS {
				add(file)
			}
		}
	}
	walk(start.Imports)
	for _, file := range start.CSS {
		add(file)
	}
	return strings.Join(append(append(append(styles, scripts...), sheets...), tags...), ""), nil
}

// Escape is e().
func Escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace(s)
}

// script encodes a value for a <script> element. PHP's @json escapes <, >, &, ' and ".
func script(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return strings.NewReplacer(`\\`, `\\`, "/", `\/`, "'", `\u0027`, `\"`, `\u0022`, `\u003c`, `\u003C`, `\u003e`, `\u003E`).Replace(string(raw)), nil
}

var (
	color      = regexp.MustCompile(`(?i)^#?([a-f\d]{3}|[a-f\d]{6})$`)
	separators = regexp.MustCompile(`[\s,]+`)
)

// theme is ValidCustomTheme::normalize().
func theme(stored string) string {
	colors := strings.FieldsFunc(stored, func(r rune) bool { return separators.MatchString(string(r)) })
	if len(stored) > 255 || len(colors) != 4 {
		return ""
	}
	for i, value := range colors {
		found := color.FindStringSubmatch(value)
		if found == nil {
			return ""
		}
		hex := strings.ToLower(found[1])
		if len(hex) == 3 {
			hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
		}
		colors[i] = "#" + hex
	}
	return strings.Join(colors, ",")
}

// jsText writes a checked value without special characters as a JavaScript string, or null.
func jsText(value string) string {
	if value == "" {
		return "null"
	}
	return "'" + value + "'"
}

func (d *document) Render(c *webauth.Context, page inertia.Props) ([]byte, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	css, app, err := d.tags()
	if err != nil {
		return nil, err
	}
	props, _ := page.Get("props").(inertia.Props)
	title := "Coolify"
	if text, ok := props.Get("title").(string); ok {
		title = text
	}
	if prefix := settings.TitlePrefix(); prefix != "" {
		title = prefix + " " + title
	}
	markers := map[string]any{"uris": c.SvelteURIs(), "page": page}
	signedIn, analytics := "    ", ""
	if c.App.Name == "Coolify Cloud" {
		analytics = `    <script defer data-domain="app.coolify.io" src="https://analytics.coollabs.io/js/plausible.js"></script>` + "\n        "
	}
	if c.User != nil {
		port := webauth.Setting("PUSHER_PORT", "")
		if _, given, err := net.SplitHostPort(c.Host()); port == "" && err == nil && given != "" {
			port = "6001"
		}
		signedIn = fmt.Sprintf("        \n        <meta name=\"coolify-realtime\" data-key=\"%s\" data-host=\"%s\" data-port=\"%s\">\n        ",
			Escape(webauth.Setting("PUSHER_APP_KEY", "")), Escape(webauth.Setting("PUSHER_HOST", "")), Escape(port))
		stars, err := starredItems(c)
		if err != nil {
			return nil, err
		}
		signedIn += "\n        <script type=\"application/json\" id=\"starred-menu-items\">" + stars + "</script>\n        "
	}
	csrf := ""
	if c.Session != nil {
		csrf = c.Session.Token()
	}
	replace := []string{"{{root}}", c.URL("/"), "{{css}}", strings.ReplaceAll(css, "{{root}}", c.URL("/")), "{{app}}", strings.ReplaceAll(app, "{{root}}", c.URL("/")),
		"{{title}}", Escape(title), "{{csrf}}", Escape(csrf), "{{theme}}", jsText(theme(settings.CustomTheme)), "{{preferred}}", strings.ReplaceAll(jsText(c.PreferredUI()), "'", `"`), "{{auth}}", analytics + signedIn}
	for name, value := range markers {
		text, err := script(value)
		if err != nil {
			return nil, err
		}
		replace = append(replace, "{{"+name+"}}", text)
	}
	return []byte(strings.NewReplacer(replace...).Replace(rootHTML)), nil
}

func starredItems(c *webauth.Context) (string, error) {
	var stored []byte
	if err := c.App.DB.QueryRowContext(c, `SELECT starred_menu_items FROM users WHERE id=$1`, c.User.ID).Scan(&stored); err != nil {
		return "", err
	}
	var items any
	if len(stored) == 0 || json.Unmarshal(stored, &items) != nil || items == nil {
		return "{}", nil
	}
	if list, ok := items.([]any); ok {
		// PHP casts the array to an object.
		object := inertia.Props{}
		for i, item := range list {
			object = object.With(fmt.Sprint(i), item)
		}
		return script(object)
	}
	return script(json.RawMessage(stored))
}
