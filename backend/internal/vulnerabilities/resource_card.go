package vulnerabilities

import (
	"cmp"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/inertia"
	"app/internal/phpvalue"
)

const otherActionsLimit = 5

// Viewer is what the user who opens the card can do.
type Viewer struct {
	CanUpdate bool
	// Commit is the short commit that a rebuild builds again, or "" without a rebuild.
	Commit string
	// Registries links to the registry logins of a server that the user can update. It is nil for other servers.
	Registries func(*PageServer) any
	// CheckQueued tells whether the version check of a scan waits or runs.
	CheckQueued func(scan int64) (bool, error)
}

var (
	rowOrder      = []string{"update_now", "update_available", "no_fix", "check_needed", "ok", "not_checked"}
	statusBadges  = map[string]string{"update_now": "Update now", "update_available": "Security update", "no_fix": "No fix yet", "check_needed": "Check needed"}
	databaseNames = map[string]string{
		"StandalonePostgresql": "PostgreSQL", "StandaloneRedis": "Redis", "StandaloneMongodb": "MongoDB", "StandaloneMysql": "MySQL",
		"StandaloneMariadb": "MariaDB", "StandaloneKeydb": "KeyDB", "StandaloneDragonfly": "Dragonfly", "StandaloneClickhouse": "ClickHouse",
		"StandaloneInfluxdb": "InfluxDB",
	}
)

func badge(status string, checking bool) (text any, kind string) {
	kind = "neutral"
	switch status {
	case "update_now":
		kind = "error"
	case "update_available":
		kind = "warning"
	}
	if checking {
		return "Checking", kind
	}
	if name := statusBadges[status]; name != "" {
		return name, kind
	}
	return nil, kind
}

// cardImage is one image that the status of the resource counts.
type cardImage struct {
	key, ref string
	name     *string
	scan     *scan // Nil without a current result.
	owner    *owner
	security security
	buttons  []string
}

// update is an action of an image that Coolify can run, or the same update of more than one image of a service.
type update struct {
	action
	owner  *owner
	button bool
	parts  []imagePart
}

// imagePart is one image of a merged update.
type imagePart struct {
	owner *owner
	action
	button bool
}

type card struct {
	*ResourcePage
	Viewer
	images  []*cardImage
	digests map[*owner]string
	merged  []*update
}

// Card is SecurityCard::for() and the time of the oldest check. The card is nil without a current scan.
func (p *ResourcePage) Card(v Viewer) (data inertia.Props, checkedAt *time.Time, err error) {
	if len(p.scans) == 0 {
		return nil, nil, nil
	}
	c := &card{ResourcePage: p, Viewer: v, digests: map[*owner]string{}}
	status, err := c.load()
	if err != nil {
		return nil, nil, err
	}
	if checkedAt = status.checkedAt; checkedAt == nil {
		for _, s := range p.scans {
			if s.scannedAt != nil && (checkedAt == nil || s.scannedAt.After(*checkedAt)) {
				checkedAt = s.scannedAt
			}
		}
	}
	rows, updates, waiting, checked := []inertia.Props{}, 0, 0, 0
	first, opened := map[*update]string{}, false
	for _, i := range c.images {
		row, checking, err := c.row(i, first, &opened)
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, row)
		if i.security.isUpdate(i.security.status) {
			updates++
		}
		if i.security.status == "check_needed" {
			waiting++
			if checking {
				checked++
			}
		}
	}
	checking := status.status == "check_needed" && waiting > 0 && waiting == checked
	text, kind := badge(status.status, checking)
	total := len(rows)
	var header any
	if total > 1 && updates > 0 {
		header = fmt.Sprintf("%d of %d images %s an update", updates, total, plural(updates == 1, "needs", "need"))
	}
	return inertia.P("status", status.status, "checking", checking, "badge", text, "badgeType", kind, "header", header, "total", total,
		"single", total == 1, "rows", rows), checkedAt, nil
}

func (c *card) isService() bool { return c.r.kind == "service" }

// load fills the images in the order of the rows, and gives the status of the resource.
func (c *card) load() (security, error) {
	var parts []image
	var names map[string]string
	if o := c.r.owners[0]; !c.isService() && o.isCompose() {
		services, err := c.l.composeServices(o)
		if err != nil {
			return security{}, err
		}
		_, names = serviceNames(services)
	}
	for _, s := range c.scans {
		if c.digests[s.owner] == "" {
			c.digests[s.owner] = shortDigest(c.more[s.id].digest)
		}
	}
	var unscanned, unchecked []*cardImage
	for _, o := range c.r.owners {
		if c.isService() && !o.isTarget() {
			continue
		}
		rules, err := c.rulesFor(o)
		if err != nil {
			return security{}, err
		}
		counted := image{}
		for _, s := range o.scans {
			i := &cardImage{key: "scan-" + s.uuid, ref: s.imageRef, scan: s, owner: o}
			if c.isService() {
				i.name = new(o.displayName())
			} else if name, named := names[bareName(s.imageRef)]; named {
				i.name = &name
			}
			if i.security, err = c.l.scanSecurity(s, rules); err != nil {
				return security{}, err
			}
			if i.buttons, err = c.l.buttons(s); err != nil {
				return security{}, err
			}
			c.images, counted.parts = append(c.images, i), append(counted.parts, &i.security.part)
		}
		if c.isService() && len(o.scans) == 0 {
			ref, err := c.l.configuredImage(o)
			if err != nil {
				return security{}, err
			}
			unscanned = append(unscanned, &cardImage{key: "owner-" + o.uuid, ref: phpvalue.Trim(ref), name: new(o.displayName()), owner: o, security: notChecked("not_scanned")})
		}
		services, err := c.l.uncheckedServices(o)
		if err != nil {
			return security{}, err
		}
		for _, s := range services {
			i := &cardImage{ref: s.image, owner: o, security: notChecked("not_scanned")}
			id := s.image
			if s.service != "" {
				i.name, id = new(s.service), s.service
			}
			sum := md5.Sum([]byte(id))
			i.key = "compose-" + hex.EncodeToString(sum[:])
			unchecked = append(unchecked, i)
		}
		counted.unchecked = len(services)
		parts = append(parts, counted)
	}
	if c.isService() {
		c.merge()
	}
	c.images = slices.Concat(c.images, unscanned, unchecked)
	slices.SortStableFunc(c.images, func(a, b *cardImage) int {
		return cmp.Or(slices.Index(rowOrder, a.security.status)-slices.Index(rowOrder, b.security.status),
			phpvalue.Compare(strings.ToLower(phpvalue.OrEmpty(a.name)), strings.ToLower(phpvalue.OrEmpty(b.name))), phpvalue.Compare(a.ref, b.ref))
	})
	if c.Off != "" {
		return notChecked(c.Off), nil
	}
	return combine(parts, c.isService(), c.l.now), nil
}

// merge finds the updates of a service that change more than one image.
func (c *card) merge() {
	groups := map[string][]entry{}
	parts := map[string][]imagePart{}
	var keys []string
	for _, i := range c.images {
		for _, e := range i.security.entries {
			key := e.updateKey()
			if key == "" {
				continue
			}
			if groups[key] == nil {
				keys = append(keys, key)
			}
			groups[key] = append(groups[key], e)
			parts[key] = append(parts[key], imagePart{i.owner, e.action, slices.Contains(i.buttons, e.Type)})
		}
	}
	for _, key := range keys {
		// A joined update has no findings of its own, unlike a single one.
		joined := mergeUpdates(groups[key])
		if len(groups[key]) < 2 || len(joined) != 1 {
			continue
		}
		u := &update{action: joined[0].action, button: true, parts: parts[key]}
		for _, part := range u.parts {
			u.button = u.button && part.button
		}
		c.merged = append(c.merged, u)
	}
}

// group is the merged update that contains the update of an image.
func (c *card) group(a action, o *owner) *update {
	if a.Type != "update_image" {
		return nil
	}
	for _, u := range c.merged {
		if slices.ContainsFunc(u.parts, func(p imagePart) bool { return p.owner == o && phpvalue.OrEmpty(p.Ref) == phpvalue.OrEmpty(a.Ref) }) {
			return u
		}
	}
	return nil
}

func shortDigest(digest string) string {
	digest = phpvalue.Trim(digest)
	if _, hash, found := strings.Cut(digest, "sha256:"); found {
		digest = hash
	}
	return digest[:min(12, len(digest))]
}

func (c *card) row(i *cardImage, first map[*update]string, opened *bool) (row inertia.Props, checking bool, err error) {
	text, status := newSentences(i.security, i.scan, i.ref, c.l.now), i.security.status
	isUpdate := i.security.isUpdate(status)
	actions := []inertia.Props{}
	if isUpdate {
		for _, e := range i.security.entries {
			actions = append(actions, c.action(&update{action: e.action, owner: i.owner, button: slices.Contains(i.buttons, e.Type)}))
		}
	}
	var primary, mergedWith, name any
	if i.name != nil {
		name = *i.name
	}
	if len(actions) > 0 {
		primary = actions[0]
		if group := c.group(i.security.entries[0].action, i.owner); group != nil {
			if with, shown := first[group]; shown {
				mergedWith, primary = with, nil
			} else {
				first[group], primary = i.ref, c.action(group)
				if i.name != nil {
					first[group] = *i.name
				}
			}
		}
	}
	single, hasProblem := len(c.images) == 1, isUpdate || status == "no_fix"
	open := single || !*opened && (hasProblem || status == "check_needed")
	*opened = *opened || open
	if status == "check_needed" && i.scan != nil && i.security.reason == "versions_unchecked" {
		if checking, err = c.CheckQueued(i.scan.id); err != nil {
			return nil, false, err
		}
	}
	sentence := text.image()
	if checking {
		sentence = "Coolify is checking for newer versions of " + plural(text.builtByCoolify(), "this app", i.ref) + "."
	}
	why, others := []inertia.Props{}, []inertia.Props{}
	var provenance, filter, override any
	if hasProblem {
		for _, r := range text.top {
			why = append(why, r.row())
		}
		provenance = text.provenance()
	}
	more := int64(0)
	if isUpdate {
		more = text.more
	}
	if len(actions) > 1 {
		others = actions[1:]
	}
	if !single {
		filter = i.ref
	}
	if i.name != nil {
		override = c.override(*i.name)
	}
	badgeText, badgeType := badge(status, checking)
	return inertia.P("key", i.key, "name", name, "ref", i.ref, "status", status, "checking", checking, "badge", badgeText, "badgeType", badgeType,
		"open", open, "sentence", sentence, "attackNote", text.attackNote(), "advice", text.advice("this "+c.noun()), "lines", text.lines(),
		"primary", primary, "mergedWith", mergedWith, "why", why, "whyMore", more, "provenance", provenance,
		"others", others[:min(len(others), otherActionsLimit)], "moreActions", max(0, len(others)-otherActionsLimit),
		"versionNotes", c.versionNotes(i.scan), "filter", filter, "override", override), checking, nil
}

func (c *card) noun() string {
	if c.r.kind == "application" {
		return "app"
	}
	return c.r.kind
}

// row is one listed problem.
func (r reason) row() inertia.Props {
	severity := phpvalue.ASCIILower(r.severity)
	score, title := "No score", ""
	var shown, note, link, signal any
	if r.score != nil {
		number, level := phpvalue.NumberFormat(*r.score, 1), "unknown"
		switch value := *r.score; {
		case value >= 9:
			level = "critical"
		case value >= 7:
			level = "high"
		case value >= 4:
			level = "medium"
		case value > 0:
			level = "low"
		}
		if score, note = number+" "+ucfirst(r.severity), "CVSS "+number; level == severity {
			shown = number
		}
	}
	if url := advisoryURL(r.id); url != nil {
		link = *url
	}
	switch r.signal {
	case "exploited":
		signal = "Used by attackers"
	case "likely":
		signal = "Likely to be exploited"
	}
	title = tidyTitle(r.title)
	return inertia.P("title", title, "display_id", r.id, "link", link, "score", score, "cvss", shown, "cvssNote", note, "severity", severity,
		"signal", signal, "exploited", r.signal == "exploited", "package", r.pkg, "version", r.version)
}

func blockedCheck(status, failure any) bool {
	return status == any("auth_required") || status == any("failed") && (failure == any("daily_limit") || failure == any("registry_tls"))
}

// versionNotes say why Coolify offers no newer version, when only the user can change that.
func (c *card) versionNotes(s *scan) []inertia.Props {
	notes := []inertia.Props{}
	if s == nil {
		return notes
	}
	note := func(ref string, status, failure any) {
		image, err := ParseImage(ref)
		if err != nil || !blockedCheck(status, failure) {
			return
		}
		server, name := c.more[s.id].server, "the server"
		if server != nil {
			name = server.Name
		}
		var text string
		var link any
		switch {
		case status == any("auth_required"):
			text = "Cannot read the tags of " + image.short() + ". Log in to " + image.Registry() + " on " + name + "."
			if server != nil {
				link = c.Registries(server)
			}
		case failure == any("daily_limit"):
			text = "Daily limit of version checks reached on " + name + ". Coolify checks again tomorrow."
		default:
			text = "Untrusted certificate on " + image.Registry() + ". Install its CA on " + name + "."
		}
		if !slices.ContainsFunc(notes, func(known inertia.Props) bool { return known.Get("text") == any(text) }) {
			notes = append(notes, inertia.P("text", text, "link", link))
		}
	}
	note(s.imageRef, s.candidateStatus(), get(s.candidates, "error"))
	if base := get(s.candidates, "base"); phpvalue.Filled(phpvalue.OrEmpty(s.baseImage)) && phpvalue.IsArray(base) && get(base, "image") == any(*s.baseImage) {
		note(*s.baseImage, get(base, "status"), get(base, "error"))
	}
	return notes
}

// override is the image that a security update set for a service of the Compose file, while the file still names the old one.
func (c *card) override(service string) any {
	o := c.r.owners[0]
	if c.isService() || !o.isCompose() || o.app.overrides == "" {
		return nil
	}
	overrides, _ := apiwrite.Decode([]byte(o.app.overrides))
	stored := get(overrides, service)
	from, isText := get(stored, "from").(string)
	to, isText2 := get(stored, "to").(string)
	document, err := compose.ParseDocument(o.app.source)
	if err != nil || !isText || !isText2 {
		return nil
	}
	images, _ := serviceImages(document)
	for _, i := range images {
		if i.service == service && phpvalue.Trim(i.image) == phpvalue.Trim(from) {
			return inertia.P("service", service, "from", from, "to", to)
		}
	}
	return nil
}

// key is SecurityCard::key(): it stays the same as long as the update changes the same images.
func (u *update) key() (string, error) {
	parts := []any{}
	for _, p := range u.parts {
		parts = append(parts, []any{morph + p.owner.model, strconv.FormatInt(p.owner.id, 10), phpvalue.OrEmpty(p.Ref)})
	}
	raw, err := apiwrite.Encode([]any{u.Type, phpvalue.Nullable(u.Image), phpvalue.Nullable(u.Ref), phpvalue.Nullable(u.Target), parts})
	sum := sha1.Sum(raw)
	return hex.EncodeToString(sum[:])[:16], err
}

func (c *card) action(u *update) inertia.Props {
	key, _ := u.key()
	var button any
	if u.button && c.r.id != 0 {
		if b := c.button(u, key); b != nil {
			button = b
		}
	}
	return inertia.P("key", key, "type", u.Type, "sentence", u.Sentence, "copy", u.Copy, "button", button)
}

func button(label, title, method string, args, actions []string, warning string) inertia.Props {
	return inertia.P("label", label, "title", title, "call", inertia.P("method", method, "args", args), "actions", actions, "warning", warning)
}

// button is nil when the user cannot run the action.
func (c *card) button(u *update, key string) inertia.Props {
	if u.Type == "rebuild" {
		if c.Commit == "" {
			return nil
		}
		return button("Rebuild", "Rebuild without cache?", "rebuild", []string{},
			[]string{"Rebuild commit " + c.Commit + " without cache.", "Redeploy the app."}, "Coolify rebuilds commit "+c.Commit+" without cache and redeploys it.")
	}
	if u.Type != "update_image" && u.Type != "pull_latest" || !c.CanUpdate {
		return nil
	}
	image, ref, tag := phpvalue.OrEmpty(u.Image), phpvalue.OrEmpty(u.Ref), phpvalue.OrEmpty(u.Target)
	if len(u.parts) > 0 {
		var changes []string
		var changed []*owner
		for _, p := range u.parts {
			for _, o := range c.using(phpvalue.OrEmpty(p.Image)) {
				line := c.change(o, phpvalue.OrEmpty(p.Image), phpvalue.OrEmpty(p.Ref))
				if at := slices.Index(changed, o); at >= 0 {
					changes[at] = line
				} else {
					changed, changes = append(changed, o), append(changes, line)
				}
			}
		}
		if len(changes) == 0 {
			return nil
		}
		return button("Update to "+tag, "Update to "+tag+"?", "updateImages", []string{key}, append(changes, c.restart()), c.warning("", ""))
	}
	if image == "" || ref == "" {
		return nil
	}
	uuid := ""
	if c.isService() {
		uuid = u.owner.uuid
	}
	args := []string{ref, uuid}
	if u.Type == "pull_latest" {
		return button("Pull latest and restart", "Pull the newest build of "+image+"?", "updateImage", args,
			[]string{"Pull the build of " + image + " that Coolify scanned.", c.restart()},
			"Coolify pulls exactly the build that it scanned, not a build pushed after the check. The settings keep "+image+", so later restarts pull its newest build as usual.")
	}
	changes := []string{}
	if c.isService() {
		for _, o := range c.using(image) {
			changes = append(changes, c.change(o, image, ref))
		}
	} else {
		changes = append(changes, c.change(u.owner, image, ref))
	}
	return button("Update to "+tag, "Update to "+tag+"?", "updateImage", args, append(changes, c.restart()), c.warning(image, ref))
}

// using are the parts of a service with the image.
func (c *card) using(image string) (owners []*owner) {
	for _, o := range c.r.owners {
		if sameTaggedImage(o.image, image) {
			owners = append(owners, o)
		}
	}
	return owners
}

func (c *card) change(o *owner, image, ref string) string {
	text := phpvalue.Trim(image+" "+c.digests[o]) + " → " + ref
	if c.isService() {
		return o.displayName() + ": " + text
	}
	return text
}

func (c *card) restart() string {
	switch c.r.kind {
	case "application":
		return "Redeploy the app."
	case "database":
		return "Restart the database."
	}
	var names []string
	for _, o := range c.r.owners {
		if name := o.displayName(); apiwrite.Bool(name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "Pull the images and restart the service."
	}
	return "Pull the images and restart the service: " + strings.Join(names, ", ") + "."
}

var majorTag = regexp.MustCompile(`(?i)^v?([0-9]+)`)

func (c *card) warning(image, ref string) string {
	switch {
	case c.isService():
		return "One-click services pin versions that work together. Check the service template before you update."
	case c.r.owners[0].isCompose():
		return "Coolify redeploys the app with the new image. Your compose file in Git does not change: Coolify keeps using the new image until the file names another one."
	case c.r.kind == "application":
		return "Coolify redeploys the app with the new image."
	}
	from, to := majorTag.FindStringSubmatch(tagOf(image)), majorTag.FindStringSubmatch(tagOf(ref))
	if name := databaseNames[c.r.model]; name != "" && from != nil && to != nil && from[1] == to[1] {
		return "This is a patch release of " + name + " " + to[1] + ". Your data stays as it is. The database restarts and is unavailable for a few seconds."
	}
	return "Check the release notes. Some updates need a data migration."
}
