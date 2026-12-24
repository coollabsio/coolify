package apivulnerabilities

import (
	"regexp"
	"strings"
)

// ImageRef is a parsed image reference. Name is the registry and the repository, as docker.io/library/nginx.
type ImageRef struct{ Name, Tag, Digest string }

func ParseImage(ref string) (ImageRef, error) {
	image, err := parseImage(ref)
	return ImageRef{image.name, image.tag, image.digest}, err
}

func (r ImageRef) Registry() string {
	registry, _, _ := strings.Cut(r.Name, "/")
	return registry
}

// IsOfficial reports an official image of Docker Hub.
func (r ImageRef) IsOfficial() bool { return (imageRef{name: r.Name}).isOfficial() }

// String is the short form that Docker shows.
func (r ImageRef) String() string {
	name := r.Name
	if rest, hub := strings.CutPrefix(name, "docker.io/"); hub {
		if name = rest; r.IsOfficial() {
			name = strings.TrimPrefix(rest, "library/")
		}
	}
	switch {
	case r.Digest != "":
		return name + "@" + r.Digest
	case r.Tag != "":
		return name + ":" + r.Tag
	}
	return name
}

func (r ImageRef) WithTag(tag string) ImageRef { return ImageRef{Name: r.Name, Tag: tag} }

var dependencyProxy = regexp.MustCompile(`^(?:[^/]+/)+dependency_proxy/containers/([^/]+(?:/[^/]+)*)$`)

// DockerHubUpstream is the image behind the dependency proxy of GitLab, which has no list of tags.
func (r ImageRef) DockerHubUpstream() (upstream ImageRef, found bool) {
	registry, repository, _ := strings.Cut(r.Name, "/")
	m := dependencyProxy.FindStringSubmatch(repository)
	if registry == "docker.io" || m == nil {
		return r, false
	}
	if !strings.Contains(m[1], "/") {
		m[1] = "library/" + m[1]
	}
	return ImageRef{Name: "docker.io/" + m[1], Tag: r.Tag}, true
}

func ValidTag(tag string) bool       { return validTag.MatchString(tag) }
func ValidDigest(digest string) bool { return validDigest.MatchString(digest) }
