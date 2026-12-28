package vulnerabilities

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"
	"app/models"
)

// RefusedUpdate is the text for an update that Coolify does not run.
type RefusedUpdate string

func (r RefusedUpdate) Error() string { return string(r) }

const (
	unknownForm      = "The compose file sets this image in a way Coolify cannot change. Change the version in the compose file."
	noComposeService = "No service of the compose file runs this image in a way Coolify can change. Change the version in the compose file."
	invalidCompose   = "The compose file of this app is not valid."
)

// ImageChange is a new version for one image of a resource.
type ImageChange struct {
	Old, New, Kind string
	tag, digest    string
	owner          *owner
}

// SameTag reports a newer build of the tag that the resource uses.
func (c *ImageChange) SameTag() bool { return c.Kind == "same_tag" }

// Pin gives the image that the next start pulls for the tag.
func (c *ImageChange) Pin() (pull string, err error) {
	if c.digest == "" {
		return "", RefusedUpdate("Coolify does not know the digest of the newer build. Check for newer versions again.")
	}
	image, err := parseImage(c.Old)
	return image.name + "@" + c.digest, err
}

// Tag is the tag of the new version.
func (c *ImageChange) Tag() string { return c.tag }

// WithTag is the image with the new tag.
func (c *ImageChange) WithTag(image string) string {
	image = phpvalue.Trim(image)
	if colon := tagColon(image); colon >= 0 {
		image = image[:colon]
	}
	return image + ":" + c.tag
}

// offered gives the updates of the status of the resource, worst first.
func (p *ResourcePage) offered() (offers []*update, err error) {
	c := &card{ResourcePage: p, digests: map[*owner]string{}}
	status, err := c.load()
	if err != nil {
		return nil, err
	}
	for _, e := range status.entries {
		if u := c.offer(e); u != nil {
			offers = append(offers, u)
		}
	}
	return offers, nil
}

func (c *card) offer(e entry) *update {
	if e.owner == "" {
		for _, u := range c.merged {
			if u.Sentence == e.Sentence {
				return u
			}
		}
	}
	for _, i := range c.images {
		if i.owner.displayName() == e.owner && i.owner.model == e.ownerType &&
			slices.ContainsFunc(i.security.entries, func(own entry) bool {
				return own.Type == e.Type && phpvalue.OrEmpty(own.Ref) == phpvalue.OrEmpty(e.Ref)
			}) {
			return &update{action: e.action, owner: i.owner, button: slices.Contains(i.buttons, e.Type)}
		}
	}
	return nil
}

func (p *ResourcePage) allowed(u *update) error {
	switch {
	case u == nil:
		return RefusedUpdate("This update is no longer offered. Reload the page.")
	case !u.button:
		return RefusedUpdate("Coolify cannot run this update. Follow the steps on this page instead.")
	case p.Server != nil && p.Server.Moved:
		return RefusedUpdate("Another Coolify instance manages this server now.")
	case p.r.app != nil && p.r.app.buildPack != "dockerimage" && !p.r.owners[0].isCompose():
		return RefusedUpdate("Coolify builds the image of this app, so there is no image to update.")
	}
	return nil
}

// Change finds an offered update of an owner. The error is a RefusedUpdate when Coolify cannot run it.
func (p *ResourcePage) Change(target *Owner, ref string) (*ImageChange, error) {
	offers, err := p.offered()
	if err != nil {
		return nil, err
	}
	var offer *update
	if i := slices.IndexFunc(offers, func(u *update) bool {
		return u.Ref != nil && *u.Ref == ref || slices.ContainsFunc(u.parts, func(part imagePart) bool { return part.Ref != nil && *part.Ref == ref })
	}); i >= 0 {
		offer = offers[i]
	}
	if err := p.allowed(offer); err != nil {
		return nil, err
	}
	return p.change(p.r.owners[slices.Index(p.Owners, target)], ref)
}

// MergedChanges finds the changes of an offered update of more than one image.
func (p *ResourcePage) MergedChanges(key string) (changes []*ImageChange, err error) {
	offers, err := p.offered()
	if err != nil {
		return nil, err
	}
	var offer *update
	for _, u := range offers {
		if len(u.parts) == 0 {
			continue
		}
		own, err := u.key()
		if err != nil {
			return nil, err
		}
		if offer == nil && own == key {
			offer = u
		}
	}
	if err := p.allowed(offer); err != nil {
		return nil, err
	}
	for _, part := range offer.parts {
		change, err := p.change(part.owner, phpvalue.OrEmpty(part.Ref))
		if err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func (p *ResourcePage) change(o *owner, ref string) (*ImageChange, error) {
	for _, s := range o.scans {
		for _, entry := range slices.Concat(s.allUpdates()) {
			if get(entry, "ref") != ref {
				continue
			}
			if reason, err := p.l.blockedReason(s); err != nil {
				return nil, err
			} else if reason != "" {
				return nil, RefusedUpdate(reason)
			}
			image, err := parseImage(ref)
			kind, _ := get(entry, "kind").(string)
			digest, _ := get(entry, "digest").(string)
			return &ImageChange{Old: s.imageRef, New: ref, Kind: kind, tag: image.tag, digest: digest, owner: o}, err
		}
	}
	return nil, RefusedUpdate("This version is not one that fixes vulnerabilities of the current image.")
}

// blockedReason is UpdateResourceImage::blockedReason(). It is empty when Coolify can change the image.
func (l *loader) blockedReason(s *scan) (string, error) {
	if s.owner.isCompose() {
		if reason, err := l.composeBlocked(s); err != nil || reason != "" {
			return reason, err
		}
	}
	if strings.Contains(s.owner.image, "$") && parseImageVariable(s.owner.image) == nil {
		return unknownForm, nil
	}
	if other, err := l.runsOtherImage(s); err != nil || !other {
		return "", err
	}
	return "The running image is not the scanned image. Scan it again to check for newer versions.", nil
}

func (l *loader) composeBlocked(s *scan) (string, error) {
	switch app := s.owner.app; {
	case app.rawCompose:
		return "This app deploys its compose file as written. Change the version in the compose file, then redeploy.", nil
	case apiwrite.Int(app.parsingVersion) < 3:
		return "Change the version in the compose file of this app, then redeploy.", nil
	case phpvalue.Filled(app.customBuildCommand):
		return "This app uses a custom build command, so Coolify cannot choose the image. Change the image in your compose file.", nil
	case phpvalue.Filled(app.customRunCommand):
		return "This app uses a custom start command, so Coolify cannot choose the image. Change the image in your compose file.", nil
	}
	services, valid := s.owner.app.services()
	if !valid {
		return invalidCompose, nil
	}
	matches, err := l.composeMatches(s.owner, services, s.imageRef)
	if err != nil || len(matches) > 0 {
		return "", err
	}
	return noComposeService, nil
}

// services gives the images of the Compose file with their variables. It reports false for a file that is not valid.
func (a *application) services() ([]serviceImage, bool) {
	document, err := compose.ParseDocument(a.source)
	if err != nil {
		return nil, false
	}
	images, valid := serviceImages(document)
	for i := range images {
		images[i].image = phpvalue.Trim(images[i].image)
	}
	return images, valid
}

// composeMatch is a service of the Compose file that runs an image, through a variable when it is set.
type composeMatch struct {
	serviceImage
	variable *imageVariable
	current  string
}

// override is an active entry of docker_compose_image_overrides.
type override struct{ from, to string }

func (a *application) activeOverrides(services []serviceImage) (names []string, active map[string]override) {
	active = map[string]override{}
	stored, _ := apiwrite.Decode([]byte(a.overrides))
	fields, _ := stored.(*apiwrite.Map)
	if fields == nil {
		return nil, active
	}
	for _, name := range fields.Keys() {
		from, isText := get(fields.Get(name), "from").(string)
		to, isText2 := get(fields.Get(name), "to").(string)
		if isText && isText2 && slices.ContainsFunc(services, func(s serviceImage) bool { return s.service == name && phpvalue.Trim(from) == s.image }) {
			names, active[name] = append(names, name), override{from, to}
		}
	}
	return names, active
}

func (l *loader) composeMatches(o *owner, services []serviceImage, ref string) (matches []composeMatch, err error) {
	_, overrides := o.app.activeOverrides(services)
	for _, s := range services {
		m := composeMatch{s, parseImageVariable(s.image), s.image}
		switch changed, isChanged := overrides[s.service]; {
		case m.variable != nil:
			values, err := l.variables("Application", o.id, []string{m.variable.key})
			if err != nil {
				return nil, err
			}
			m.current = m.variable.resolve(values[m.variable.key])
		case strings.Contains(s.image, "$"):
			continue
		case isChanged:
			m.current = changed.to
		}
		if sameTaggedImage(m.current, ref) {
			matches = append(matches, m)
		}
	}
	return matches, nil
}

// VariableValue is a new value for a variable of the resource.
type VariableValue struct{ Key, Value string }

// PartImage is a new image for a part of a service.
type PartImage struct {
	Model     string // The class below App\Models.
	ID        int64
	UUID, New string
}

// UpdatePlan is the configuration that starts the new images.
type UpdatePlan struct {
	Variables []VariableValue
	Overrides *apiwrite.Map // docker_compose_image_overrides of an application.
	Source    string        // The new Compose file of a service. It is empty when it does not change.
	Parts     []PartImage
	Updated   []string // The UUIDs of the changed parts of a service.

	keys map[string]string // The variable of each changed service of the Compose file.
}

func (u *UpdatePlan) add(service, key, value string) error {
	u.keys[service] = key
	for _, v := range u.Variables {
		if v.Key == key && v.Value != value {
			return RefusedUpdate("The variable " + key + " sets more than one of these images. Change the versions in the compose file.")
		} else if v.Key == key {
			return nil
		}
	}
	u.Variables = append(u.Variables, VariableValue{key, value})
	return nil
}

// valueFor is the value of the variable that starts the current image with another tag.
func (v imageVariable) valueFor(current, tag string) string {
	if v.prefix != "" {
		return tag
	}
	return WithTag(current, tag)
}

// WithTag replaces the tag of an image.
func WithTag(image, tag string) string {
	image = phpvalue.Trim(image)
	if colon := strings.LastIndexByte(image, ':'); colon > strings.LastIndexByte(image, '/') {
		image = image[:colon]
	}
	return image + ":" + tag
}

// Plan gives the configuration of a Compose application or a service with the changes.
func (p *ResourcePage) Plan(changes []*ImageChange) (*UpdatePlan, error) {
	plan := &UpdatePlan{keys: map[string]string{}}
	changes = slices.DeleteFunc(slices.Clone(changes), (*ImageChange).SameTag)
	if p.r.kind == "service" {
		return plan, p.planService(plan, changes)
	}
	return plan, p.planApplication(plan, changes)
}

func (p *ResourcePage) planApplication(plan *UpdatePlan, changes []*ImageChange) error {
	o := p.r.owners[0]
	services, valid := o.app.services()
	if !valid {
		return RefusedUpdate(invalidCompose)
	}
	names, overrides := o.app.activeOverrides(services)
	for _, change := range changes {
		matches, err := p.l.composeMatches(o, services, change.Old)
		if err != nil {
			return err
		}
		if len(matches) == 0 {
			return RefusedUpdate(noComposeService)
		}
		for _, m := range matches {
			if m.variable != nil {
				if err := plan.add(m.service, m.variable.key, m.variable.valueFor(m.current, change.tag)); err != nil {
					return err
				}
				continue
			}
			if _, known := overrides[m.service]; !known {
				names = append(names, m.service)
			}
			overrides[m.service] = override{m.image, WithTag(m.current, change.tag)}
		}
	}
	for _, s := range services {
		variable := parseImageVariable(s.image)
		if variable == nil || plan.keys[s.service] != "" {
			continue
		}
		if slices.ContainsFunc(plan.Variables, func(v VariableValue) bool { return v.Key == variable.key }) {
			return RefusedUpdate("The variable " + variable.key + " also sets the image of " + s.service + ". Change the versions in the compose file.")
		}
	}
	for _, name := range names {
		if plan.Overrides == nil {
			plan.Overrides = apiwrite.M()
		}
		plan.Overrides.Set(name, apiwrite.M("from", overrides[name].from, "to", overrides[name].to))
	}
	return refuseOtherUses(o.app.source, plan)
}

func (p *ResourcePage) planService(plan *UpdatePlan, changes []*ImageChange) error {
	source, err := p.source()
	if err != nil {
		return err
	}
	var parts []*owner
	tags, uuids := map[*owner]string{}, []string{}
	for _, change := range changes {
		raw := phpvalue.Trim(change.owner.image)
		if !strings.Contains(raw, "$") {
			using := (&card{ResourcePage: p}).using(change.Old)
			if len(using) == 0 {
				return RefusedUpdate("No application or database of this service runs this image.")
			}
			for _, o := range using {
				if tags[o] == "" {
					parts = append(parts, o)
				}
				tags[o] = change.tag
			}
			continue
		}
		variable := parseImageVariable(raw)
		current, err := p.l.configuredImage(change.owner)
		if err != nil {
			return err
		}
		if variable == nil || !sameTaggedImage(current, change.Old) {
			return RefusedUpdate(unknownForm)
		}
		for _, o := range p.r.owners {
			shared := parseImageVariable(o.image)
			if shared != nil && shared.key == variable.key && !slices.ContainsFunc(changes, func(c *ImageChange) bool { return c.owner == o }) {
				return RefusedUpdate("The variable " + variable.key + " also sets the image of " + o.name + ". Change the versions in the compose file.")
			}
		}
		if err := plan.add(change.owner.name, variable.key, variable.valueFor(current, change.tag)); err != nil {
			return err
		}
		uuids = append(uuids, change.owner.uuid)
	}
	if err := refuseOtherUses(source, plan); err != nil {
		return err
	}
	for _, o := range parts {
		plan.Parts = append(plan.Parts, PartImage{o.model, o.id, o.uuid, WithTag(o.image, tags[o])})
		plan.Updated = append(plan.Updated, o.uuid)
	}
	for _, uuid := range uuids {
		if !slices.Contains(plan.Updated, uuid) {
			plan.Updated = append(plan.Updated, uuid)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	document, _ := compose.ParseDocument(source)
	root, _ := document.(*php.Array)
	root = root.Clone() // Two services can share one value through an alias.
	services := root.Array("services")
	if services == nil {
		return RefusedUpdate("The compose file of this service is not valid.")
	}
	for i, o := range parts {
		service, _ := services.Get(o.name).(*php.Array)
		image, ok := service.Get("image").(string)
		if !ok || phpvalue.Trim(image) != phpvalue.Trim(o.image) {
			return RefusedUpdate("The compose file sets the image of " + o.name + " in another way. Change it in the compose file.")
		}
		service.Set("image", plan.Parts[i].New)
	}
	plan.Source = yaml.Dump(root, yaml.Options{Inline: 10, Indent: 2})
	return nil
}

func (p *ResourcePage) source() (string, error) {
	return models.Value[models.Service, string](models.WithTrashed(p.l.ctx), "docker_compose_raw", "id=$1", p.r.id)
}

// refuseOtherUses refuses a variable that the Compose file also uses outside of the changed images.
func refuseOtherUses(source string, plan *UpdatePlan) error {
	if len(plan.keys) == 0 {
		return nil
	}
	document, err := compose.ParseDocument(source)
	root, _ := document.(*php.Array)
	if err != nil || root == nil {
		return RefusedUpdate("The compose file is not valid.")
	}
	root = root.Clone()
	services, _ := root.Get("services").(*php.Array)
	for service := range plan.keys {
		if one, ok := services.Get(service).(*php.Array); ok {
			one.Delete("image")
		}
	}
	for _, v := range plan.Variables {
		if uses(root, regexp.MustCompile(`\$\{?`+v.Key+`(?:[^A-Za-z0-9_]|\z)`)) {
			return RefusedUpdate("The compose file uses the variable " + v.Key + " in another place too. Change the version in the compose file.")
		}
	}
	return nil
}

func uses(value any, pattern *regexp.Regexp) bool {
	switch value := value.(type) {
	case string:
		return pattern.MatchString(value)
	case *php.Array:
		return slices.ContainsFunc(value.Keys(), func(key any) bool { return uses(key, pattern) || uses(value.Get(key), pattern) })
	}
	return false
}
