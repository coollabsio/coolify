package deployment

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"app/internal/golden"
)

type previewFile struct {
	FSPath    string `json:"fs_path"`
	MountPath string `json:"mount_path"`
	Directory bool   `json:"is_directory"`
	Suffix    bool   `json:"is_preview_suffix_enabled"`
}

func (f helperInput) previewVolumes() string {
	if len(f.Application.Files) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("        volumes:\n")
	for _, file := range f.Application.Files {
		fmt.Fprintf(&out, "            - '%s-pr-%d:%s'\n", file.FSPath, f.Deployment.PR, file.MountPath)
	}
	return out.String()
}

// PlanPreview plans Dockerfile previews with isolated storage and no custom
// preview variables. Production variables never enter the preview environment.
func PlanPreview(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a := f.Application
		if f.Deployment.PR <= 0 || a.Pack != "dockerfile" || a.Settings.Builder || !identifier.MatchString(a.UUID) || !identifier.MatchString(f.Server.User) || len(imageRoutes(a.Domains)) != 1 {
			return errors.New("unsupported preview configuration")
		}
		for _, v := range a.Variables {
			if v.Preview {
				return errors.New("unsupported custom preview variable")
			}
		}
		allowedPath := regexp.MustCompile(`^(/[a-zA-Z0-9._-]+)+$`)
		for _, file := range a.Files {
			if !file.Suffix || !strings.HasPrefix(file.FSPath, "/data/coolify/applications/"+a.UUID+"/") ||
				!allowedPath.MatchString(file.FSPath) || !allowedPath.MatchString(file.MountPath) ||
				path.Clean(file.FSPath) != file.FSPath || path.Clean(file.MountPath) != file.MountPath {
				return errors.New("unsupported preview storage")
			}
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}
		if err = f.dockerfileBuild(t, commit); err != nil {
			return err
		}
		return f.afterBuild(t, commit)
	})
}

func (f helperInput) previewContainer() string {
	return fmt.Sprintf("%s-pr-%d", f.Application.UUID, f.Deployment.PR)
}
func (f helperInput) previewTag() string {
	return fmt.Sprintf("pr-%d-%s", f.Deployment.PR, f.Deployment.UUID)
}

// A failed inspection or unreadable labels must not permit the image to run.
func (f helperInput) previewImageAllowed(batch func(string) golden.Reply) bool {
	if f.Preview.SameRepository && !f.Application.Settings.Public {
		return true
	}
	image := f.Application.UUID + ":" + f.previewTag()
	r := batch("docker image inspect --format '{{json .Config.Labels}}' " + quote(image) + " 2>/dev/null")
	var labels map[string]string
	if r.ExitCode != 0 || json.Unmarshal([]byte(r.Stdout), &labels) != nil {
		return false
	}
	for key := range labels {
		if key == "coolify.deploymentId" || key == "coolify.build-fingerprint" {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if strings.HasPrefix(key, "traefik.") || strings.HasPrefix(key, "caddy") || strings.HasPrefix(key, "coolify.") {
			return false
		}
	}
	return true
}

// LocalFileVolume probes only non-directory targets before startup.
func (f helperInput) probePreviewFiles(batch func(string) golden.Reply, sudo string) {
	var paths []string
	for _, file := range f.Application.Files {
		if !file.Directory {
			paths = append(paths, quote(fmt.Sprintf("%s-pr-%d", file.FSPath, f.Deployment.PR)))
		}
	}
	if len(paths) == 0 {
		return
	}
	const probe = `i=0
for path in "$@"; do
    i=$((i + 1))
    if [ -L "$path" ]; then
        if [ -f "$path" ]; then state=file; else state=other; fi
    elif [ -f "$path" ]; then
        state=file
    elif [ -d "$path" ]; then
        state=directory
        if entries=$(ls -A "$path" 2>/dev/null); then
            if [ -z "$entries" ]; then state=empty-directory; fi
        fi
    elif [ -e "$path" ]; then
        state=other
    else
        state=missing
    fi
    printf "%s:%s\n" "$i" "$state"
done`
	cmd := "sh -c " + quote(probe) + " sh " + strings.Join(paths, " ")
	if sudo != "" {
		cmd = "bash -c " + quote(cmd)
	}
	batch(cmd)
}
