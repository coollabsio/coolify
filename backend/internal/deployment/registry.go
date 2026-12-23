package deployment

import (
	"slices"
	"strings"
)

// Offline projection of Application::memberWhoCanReplaceImageOutsideAccess.
// The golden fixtures model one application and other projects' databases.
// This subset cannot authorize a live push, which also needs service and
// application inventory and the full PHP policies.
type registryFixture struct {
	Project     struct{ UUID string }
	Application struct {
		UUID       string
		Repository string `json:"docker_registry_image_name"`
	}
	Projects []struct {
		UUID      string
		Databases []struct{ UUID, Image string }
	}
	Members []registryMember
}

type registryMember struct {
	Role   string
	Access []struct {
		Scope, UUID string
		Levels      []string
	}
}

func (m registryMember) writes(project, resource string) bool {
	if m.Role == "owner" || m.Role == "admin" {
		return true
	}
	for _, grant := range m.Access {
		if !slices.Contains(grant.Levels, "write") && !slices.Contains(grant.Levels, "root") {
			continue
		}
		switch {
		case grant.Scope == "team",
			grant.Scope == "project" && project != "" && grant.UUID == project,
			grant.Scope == "resource" && resource != "" && grant.UUID == resource:
			return true
		}
	}
	return false
}

func (f registryFixture) allowPush() bool {
	if f.Application.Repository == "" {
		return false
	}
	target := imageRepository(f.Application.Repository)
	for _, member := range f.Members {
		if !member.writes(f.Project.UUID, f.Application.UUID) {
			continue
		}
		for _, project := range f.Projects {
			for _, db := range project.Databases {
				if imageRepository(db.Image) == target && !member.writes(project.UUID, db.UUID) {
					return false
				}
			}
		}
	}
	return true
}

// Drop digests and tags, keeping the registry port and Docker Hub aliases.
func imageRepository(image string) string {
	name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(image)), "@")
	if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
		name = name[:colon]
	}
	registry, path, slash := strings.Cut(name, "/")
	if !slash || (!strings.ContainsAny(registry, ".:") && registry != "localhost") {
		registry, path = "docker.io", name
	}
	switch registry {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		registry = "docker.io"
	}
	if registry == "docker.io" && !strings.Contains(path, "/") {
		path = "library/" + path
	}
	return registry + "/" + path
}
