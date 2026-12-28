package vulnerabilities

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

const coolifyText = "Update Coolify to get a newer version."

// The action types in the order of the PHP enum.
var actionTypes = []string{"update_image", "pull_latest", "change_base", "rebuild", "upgrade_in_dockerfile", "upgrade_package", "rebuild_in_ci"}

type action struct {
	Type     string  `json:"type"`
	Sentence string  `json:"sentence"`
	Target   *string `json:"target"`
	Copy     *string `json:"copy"`
	Image    *string `json:"image"`
	Ref      *string `json:"ref"`

	fixedIDs []string // The findings that it fixes.
}

// plan collects the findings that one action fixes.
type plan struct {
	kind, pkg, fixedIn string
	versions, ids      []string
}

// scanActions is the result of SecurityActions::forScan().
type scanActions struct {
	actions []action
	// byFinding gives the index of the action that fixes a finding.
	byFinding map[string]int
	// eol is the index of the action that leaves an end-of-life system, or -1.
	eol int
}

func (a scanActions) state(f finding) string {
	if _, found := a.byFinding[f.id]; found || f.hasFix() {
		return "fixed"
	}
	return "no_fix"
}

func (s *scan) imageKind() string {
	app := s.owner.app
	if !s.buildsImage || app == nil {
		return "third_party"
	}
	switch app.buildPack {
	case "dockerimage":
		return "docker_image"
	case "dockerfile":
		return "dockerfile"
	case "dockercompose":
		return "compose"
	}
	return "builder"
}

// candidateEntries reads a list or the entries of an object.
func (s *scan) candidateEntries() []any {
	entries := s.candidates
	if fields, ok := entries.(*phpvalue.Map); ok {
		entries = fields.Get("entries")
	}
	if !phpvalue.IsArray(entries) {
		return nil
	}
	return phpvalue.ArrayItems(entries)
}

func (s *scan) candidateStatus() any {
	if fields, ok := s.candidates.(*phpvalue.Map); ok {
		return fields.Get("status")
	}
	return nil
}

// allUpdates is ImageScan::updateCandidates(): the better images of the same release line, and the newer builds of the same tag.
func (s *scan) allUpdates() (line, sameTag []any) {
	current, err := parseImage(s.imageRef)
	if err != nil || current.digest != "" {
		return nil, nil
	}
	for _, entry := range s.candidateEntries() {
		text, ok := get(entry, "ref").(string)
		if !ok || get(entry, "better") != true {
			continue
		}
		ref, err := parseImage(text)
		if err != nil || ref.name != current.name || ref.digest != "" || ref.tag == "" {
			continue
		}
		switch same := ref.tag == current.effectiveTag(); {
		case !same && get(entry, "kind") == "line":
			line = append(line, entry)
		case same && get(entry, "kind") == "same_tag":
			sameTag = append(sameTag, entry)
		}
	}
	return line, sameTag
}

// updates gives the first entry of both kinds.
func (s *scan) updates() (line, sameTag any) {
	lines, sameTags := s.allUpdates()
	if len(lines) > 0 {
		line = lines[0]
	}
	if len(sameTags) > 0 {
		sameTag = sameTags[0]
	}
	return line, sameTag
}

// betterBase is BaseImageCheck::betterBase().
func (s *scan) betterBase() (entry any, to string) {
	from := phpvalue.OrEmpty(s.baseImage)
	base := get(s.candidates, "base")
	if from == "" || get(base, "status") != "ok" || get(base, "image") != from || !phpvalue.IsArray(get(base, "entries")) {
		return nil, ""
	}
	for _, entry := range phpvalue.ArrayItems(get(base, "entries")) {
		ref, ok := get(entry, "ref").(string)
		if !ok || get(entry, "kind") != "line" || get(entry, "better") != true {
			continue
		}
		current, err := parseImage(from)
		candidate, err2 := parseImage(ref)
		if err != nil || err2 != nil || current.tag == "" || current.digest != "" || candidate.tag == "" ||
			candidate.tag == current.tag || candidate.name != current.name {
			return nil, ""
		}
		return entry, from[:strings.LastIndexByte(from, ':')] + ":" + candidate.tag
	}
	return nil, ""
}

// baseIDs reports false while Coolify does not know which findings come from the base image.
func (s *scan) baseIDs() (map[string]bool, bool) {
	from := phpvalue.OrEmpty(s.baseImage)
	if !phpvalue.Filled(from) {
		return nil, true
	}
	base := get(s.candidates, "base")
	if _, counted := get(base, "attributable").(int64); !counted || get(base, "image") != from {
		return nil, false
	}
	return idSet(get(base, "attributable_ids")), true
}

func idSet(ids any) map[string]bool {
	set := map[string]bool{}
	for _, id := range phpvalue.ArrayItems(ids) {
		if id, ok := id.(string); ok && id != "" {
			set[strings.ToLower(id)] = true
		}
	}
	return set
}

func hits(ids []string, set map[string]bool) bool {
	return slices.ContainsFunc(ids, func(id string) bool { return set[id] })
}

var languagePackages = []string{"npm", "python", "go-module", "java-archive", "gem", "php-composer", "rust-crate", "dotnet"}

func (l *loader) scanActions(s *scan, rules relevance) (scanActions, error) {
	kind := s.imageKind()
	var line, sameTag, base any
	var newBase string
	var fromBase map[string]bool
	originKnown := true
	switch kind {
	case "third_party", "docker_image":
		line, sameTag = s.updates()
	case "dockerfile":
		base, newBase = s.betterBase()
		fromBase, originKnown = s.baseIDs()
	}
	lineFixed, sameTagFixed, baseFixed := idSet(get(line, "fixed_ids")), idSet(get(sameTag, "fixed_ids")), idSet(get(base, "fixed_ids"))
	var beforeRebuild map[string]bool
	plans := map[string]*plan{}
	var keys []string
	add := func(key, kind string) *plan {
		if plans[key] == nil {
			plans[key] = &plan{kind: kind}
			keys = append(keys, key)
		}
		return plans[key]
	}
	planOf := map[string]string{}
	for _, f := range s.findings {
		if !rules.relevant(f) {
			continue
		}
		ids, isFromBase := f.ids(), hits(f.ids(), fromBase)
		ownFix := f.hasFix() && originKnown && !isFromBase
		var what string
		switch {
		case hits(ids, lineFixed):
			what = "update_image"
		case hits(ids, sameTagFixed):
			what = "pull_latest"
		case isFromBase && hits(ids, baseFixed):
			what = "change_base"
		case kind == "dockerfile" && f.isOSPackage() && ownFix:
			if beforeRebuild == nil {
				var err error
				if beforeRebuild, err = l.idsBeforeForcedRebuild(s); err != nil {
					return scanActions{}, err
				}
			}
			what = "rebuild"
			if hits(ids, beforeRebuild) {
				what = "upgrade_in_dockerfile"
			}
		case kind != "third_party" && ownFix && slices.Contains(languagePackages, phpvalue.ASCIILower(f.kind)):
			what = "upgrade_package"
		case kind == "docker_image" && f.isOSPackage() && f.hasFix():
			what = "rebuild_in_ci"
		default:
			continue
		}
		key := what
		if what == "upgrade_package" || what == "upgrade_in_dockerfile" {
			key += ":" + phpvalue.ASCIILower(f.kind) + "|" + f.pkg
			p := add(key, what)
			p.pkg = f.pkg
			p.fixedIn = higherVersion(p.fixedIn, phpvalue.OrEmpty(f.fixedIn))
			p.versions = append(p.versions, f.version)
		}
		if p := add(key, what); !slices.Contains(p.ids, f.id) {
			p.ids = append(p.ids, f.id)
		}
		if planOf[f.id] == "" {
			planOf[f.id] = key
		}
	}
	eol := ""
	if phpvalue.IsArray(get(s.summary, "eol_distro")) {
		switch {
		case line != nil && !apiwrite.Bool(get(line, "eol")):
			eol = "update_image"
		case sameTag != nil && !apiwrite.Bool(get(sameTag, "eol")):
			eol = "pull_latest"
		case base != nil && !apiwrite.Bool(get(base, "eol")):
			eol = "change_base"
		}
		if eol != "" {
			add(eol, eol)
		}
	}
	slices.SortStableFunc(keys, func(a, b string) int {
		return slices.Index(actionTypes, plans[a].kind) - slices.Index(actionTypes, plans[b].kind)
	})
	blocked := false
	if s.owner.isCompose() && (line != nil || sameTag != nil) {
		var err error
		if blocked, err = l.updateBlocked(s); err != nil {
			return scanActions{}, err
		}
	}
	result := scanActions{byFinding: map[string]int{}, eol: slices.Index(keys, eol)}
	for _, key := range keys {
		ref := get(line, "ref")
		if plans[key].kind == "pull_latest" {
			ref = get(sameTag, "ref")
		}
		result.actions = append(result.actions, s.action(*plans[key], apiwrite.String(ref), newBase, blocked))
	}
	for id, key := range planOf {
		result.byFinding[id] = slices.Index(keys, key)
	}
	return result, nil
}

func (s *scan) action(p plan, ref, newBase string, blocked bool) action {
	result := action{Type: p.kind, Image: &s.imageRef, fixedIDs: p.ids}
	compose := s.owner.isCompose()
	switch p.kind {
	case "update_image", "pull_latest":
		image, _ := parseImage(ref)
		result.Ref, result.Target = &ref, &image.tag
		switch {
		case s.owner.isCoolify():
			result.Sentence = coolifyText
		case p.kind == "update_image" && compose && blocked:
			result.Sentence = "Change the version to " + image.tag + " in the compose file of this app, then redeploy."
		case p.kind == "update_image":
			result.Sentence = "Update to " + image.tag + "."
		case compose && blocked:
			result.Sentence = "A newer build of this image fixes it. Redeploy this app to pull it."
		case compose:
			result.Sentence = "Pull the newer build of " + ref + " and redeploy."
		default:
			result.Sentence = "Pull the newer build of " + ref + " and restart."
		}
	case "change_base":
		result.Sentence = "Change the base image to " + newBase + " in your Dockerfile, then redeploy."
		result.Target, result.Copy = &newBase, new("FROM "+newBase)
	case "rebuild":
		result.Sentence = "Rebuild without cache to get the fixed system packages."
	case "upgrade_in_dockerfile":
		result.Sentence = "Upgrade " + p.pkg + " to " + p.fixedIn + " or later in your Dockerfile."
		result.Target = &p.pkg
	case "upgrade_package":
		result.Sentence = "Upgrade " + p.pkg + " to " + p.fixedIn + " or later, then redeploy."
		if p.changesMajor() {
			result.Sentence += " This is a major version change. Check for breaking changes."
		}
		result.Target, result.Copy = &p.pkg, new(p.pkg+" "+p.fixedIn)
	case "rebuild_in_ci":
		result.Sentence = "Rebuild the image in your CI, then redeploy."
	}
	return result
}

func higherVersion(current, candidate string) string {
	if current == "" {
		return candidate
	}
	number := func(version string) string {
		if version != "" && (version[0] == 'v' || version[0] == 'V') {
			return version[1:]
		}
		return version
	}
	a, b := number(current), number(candidate)
	starts := func(version string) bool { return version != "" && version[0] >= '0' && version[0] <= '9' }
	if !starts(b) || starts(a) && phpvalue.CompareVersions(b, a) <= 0 {
		return current
	}
	return candidate
}

var majorVersion = regexp.MustCompile(`^[vV]?([0-9]+)`)

func (p plan) changesMajor() bool {
	major := func(version string) (int64, bool) {
		m := majorVersion.FindStringSubmatch(version)
		if m == nil {
			return 0, false
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return n, true
	}
	target, known := major(p.fixedIn)
	return known && slices.ContainsFunc(p.versions, func(version string) bool {
		n, known := major(version)
		return known && n != target
	})
}
