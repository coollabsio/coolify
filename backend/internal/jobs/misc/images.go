package misc

import (
	"cmp"
	"context"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

const rclonePin = "rclone/rclone:1.75.2@sha256:2687085f718d3c628f7fdfb77c52a1d344332aed543110bb88088f2c70d43eb5"

// rcloneImage is RcloneTransfer::image().
func rcloneImage(ctx context.Context, d *live.Deps) (string, error) {
	registry := cmp.Or(os.Getenv("REGISTRY_URL"), "docker.io")
	image := cmp.Or(os.Getenv("RCLONE_IMAGE"), registry+"/"+rclonePin)
	rest, isDefault := strings.CutPrefix(image, registry+"/rclone/rclone:")
	if !isDefault {
		return image, nil
	}
	configured, err := instanceRegistry(ctx, d)
	return configured + "/rclone/rclone:" + rest, err
}

var registryPrefix = regexp.MustCompile(`^[^/]*[.:][^/]*/|^localhost/`)

// listPattern matches an image as docker images lists it, with any registry. An image pulled by digest is listed as
// repo@digest, so its digest identifies it.
func listPattern(image string) string {
	if i := strings.LastIndex(image, "@"); i >= 0 {
		return "@" + escapeERE(image[i+1:]) + "$"
	}
	name := strings.TrimPrefix(registryPrefix.ReplaceAllString(image, ""), "library/")
	if !strings.Contains(path.Base(name), ":") {
		name += ":latest"
	}
	return "(^|/)" + escapeERE(name) + "$"
}

type serverImage struct{ repository, tag, created, id, ref string }

func (i serverImage) isPreview() bool { return strings.HasPrefix(i.tag, "pr-") }
func (i serverImage) isBuild() bool   { return !i.isPreview() && strings.HasSuffix(i.tag, "-build") }

// has is Collection::contains(), which compares two numeric texts as numbers.
func has(list []string, text string) bool {
	return slices.ContainsFunc(list, func(other string) bool { return php.LooseEqual(other, text) })
}

// removeApplicationImages removes the old images of the applications. The newest ones stay for a rollback.
func (c *cleanupRun) removeApplicationImages(ctx context.Context, applications []cleanedApplication) ([]any, error) {
	var log []any
	if len(applications) == 0 {
		return log, nil
	}
	out, err := c.run(ctx, "docker ps -a --format '{{.Names}}#{{.Image}}' 2>/dev/null || true")
	if err != nil {
		return nil, err
	}
	var used []string // Images of containers, running or stopped.
	for line := range strings.SplitSeq(out.Text, "\n") {
		if line != "" && line != "0" {
			_, image, _ := strings.Cut(line, "#")
			used = append(used, image)
		}
	}
	if out, err = c.run(ctx, "docker images --format '{{.Repository}}#{{.Tag}}#{{.CreatedAt}}#{{.Digest}}#{{.ID}}' --digests 2>/dev/null || true"); err != nil {
		return nil, err
	}
	images := readImages(out.Text)

	// A deployment starts its containers only after the build or the pull, so its application keeps all images.
	deploying, err := column[string](ctx, c.DB, `SELECT application_id FROM application_deployment_queues WHERE `+activeStatus+` AND updated_at>=$1::timestamp`, c.activeSince())
	if err != nil {
		return nil, err
	}
	var remove []string
	for _, a := range applications {
		if slices.Contains(deploying, itoa(a.id)) {
			continue
		}
		keep := int(a.keep)
		if c.noRetention {
			keep = 0
		}
		remove = append(remove, oldImages(images, used, a.repository, keep)...)
	}
	var unique []string
	for _, ref := range remove {
		if !slices.Contains(unique, ref) {
			unique = append(unique, ref)
		}
	}
	for chunk := range slices.Chunk(unique, 100) {
		command := "docker rmi " + stopping.QuoteAll(chunk) + " 2>/dev/null || true"
		out, err := c.run(ctx, command)
		if err != nil {
			return nil, err
		}
		if out.Null {
			out.Text = "Images removed or were in use"
		}
		log = append(log, entry(command, remote.Redact(out.Text, nil, nil)))
	}
	return log, nil
}

func readImages(list string) []serverImage {
	var images []serverImage
	for line := range strings.SplitSeq(list, "\n") {
		fields := append(strings.SplitN(line, "#", 5), "", "", "", "")
		image := serverImage{repository: fields[0], tag: fields[1], created: fields[2], id: fields[4]}
		switch digest := fields[3]; {
		case line == "" || line == "0" || image.repository == "<none>":
			continue
		case image.tag != "" && image.tag != "<none>":
			image.ref = image.repository + ":" + image.tag
		case strings.HasPrefix(digest, "sha256:"):
			image.ref = image.repository + "@" + digest
		default:
			continue
		}
		images = append(images, image)
	}
	return images
}

// oldImages selects the images of an application to remove. Its repositories are <name> and, for the services of a
// Compose file, <name>_<service>. Each one keeps its own newest images.
func oldImages(images []serverImage, used []string, name string, keep int) []string {
	var order []string
	groups := map[string][]serverImage{}
	for _, image := range images {
		rest, found := strings.CutPrefix(image.repository, name)
		if !found || strings.Contains(rest, "/") {
			continue
		}
		if groups[image.repository] == nil {
			order = append(order, image.repository)
		}
		groups[image.repository] = append(groups[image.repository], image)
	}
	var remove []string
	for _, repository := range order {
		var kept []string // Tags of the images in use and of the newest images.
		var regular, builds []serverImage
		usedRefs := map[string]bool{}
		for _, image := range groups[repository] {
			if has(used, image.ref) || image.id != "" && has(used, image.id) {
				kept = append(kept, image.tag)
				usedRefs[image.ref] = true
			}
		}
		for _, image := range groups[repository] {
			switch {
			case image.isPreview():
				remove = append(remove, image.ref)
			case image.isBuild():
				builds = append(builds, image)
			case !usedRefs[image.ref]:
				regular = append(regular, image)
			}
		}
		slices.SortStableFunc(regular, func(a, b serverImage) int { return cmp.Compare(b.created, a.created) })
		for i, image := range regular {
			if i < keep {
				kept = append(kept, image.tag)
			} else {
				remove = append(remove, image.ref)
			}
		}
		for _, image := range builds {
			if !has(kept, strings.TrimSuffix(image.tag, "-build")) {
				remove = append(remove, image.ref)
			}
		}
	}
	return remove
}
