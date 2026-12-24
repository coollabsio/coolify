package misc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"app/internal/live"
	"app/internal/stopping"
)

func inDev() bool { return os.Getenv("APP_ENV") == "local" }

// helperVersion is getHelperVersion().
func helperVersion(ctx context.Context, d *live.Deps) (string, error) {
	var upstream struct {
		Helper map[string]struct{ Version string }
	}
	raw, err := os.ReadFile(filepath.Join(d.Instance.Root, "upstream.json"))
	if err == nil {
		err = json.Unmarshal(raw, &upstream)
	}
	if err != nil || len(upstream.Helper) != 1 {
		return "", errors.New("cannot read the helper version from upstream.json")
	}
	var version string
	for _, line := range upstream.Helper {
		version = line.Version
	}
	var fetched, dev string
	if err := d.DB.QueryRowContext(ctx, `SELECT coalesce(max(helper_version), ''), coalesce(max(dev_helper_version), '') FROM instance_settings WHERE id=0`).Scan(&fetched, &dev); err != nil {
		return "", err
	}
	if inDev() && dev != "" && dev != "0" {
		return dev, nil
	}
	if fetched != "" && fetched != "0" && newer(fetched, version) {
		return fetched, nil
	}
	return version, nil
}

// newer is version_compare($a, $b, '>') for versions of digits and dots.
func newer(a, b string) bool {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(left), len(right)) {
		var x, y int
		if i < len(left) {
			x, _ = strconv.Atoi(left[i])
		}
		if i < len(right) {
			y, _ = strconv.Atoi(right[i])
		}
		if x != y {
			return x > y
		}
	}
	return len(left) > len(right)
}

// helperImage is coolifyHelperImage().
func helperImage(ctx context.Context, d *live.Deps) (string, error) {
	registry := cmp.Or(os.Getenv("REGISTRY_URL"), "docker.io")
	if image := os.Getenv("HELPER_IMAGE"); image != "" && image != registry+"/coollabsio/coolify-helper" {
		return image, nil
	}
	configured, err := instanceRegistry(ctx, d)
	return configured + "/coollabsio/coolify-helper", err
}

// instanceRegistry is coolifyRegistryUrl().
func instanceRegistry(ctx context.Context, d *live.Deps) (configured string, err error) {
	err = d.DB.QueryRowContext(ctx, `SELECT coalesce(max(docker_registry_url), '') FROM instance_settings WHERE id=0`).Scan(&configured)
	if configured == "" || configured == "0" {
		configured = "docker.io"
	}
	return configured, err
}

// railpackCommand is railpackBuilderHelperCommand(): it runs a script while it holds the lock of the Railpack builder.
func railpackCommand(s *stopping.Server, image, script string) string {
	metadata := "$HOME/.docker/buildx"
	if inDev() && (s.ID == 0 || s.IP == "host.docker.internal") {
		metadata = "coolify-buildx"
	}
	return "docker run --rm -v " + metadata + ":/root/.docker/buildx -v /var/run/docker.sock:/var/run/docker.sock " + image + " bash -c '" +
		"exec 9>/root/.docker/buildx/coolify-railpack.lock; if flock -s 9; then :; else exit $?; fi; " + script + "; status=$?; " +
		"if flock -n -x 9; then DOCKER_CONFIG=/root/.docker docker buildx stop coolify-railpack >/dev/null 2>&1; fi; exit $status' 2>/dev/null || true"
}

var ereSpecial = regexp.MustCompile(`[.\\+*?\[\]^$(){}|]`)

// escapeERE escapes a text for grep -E.
func escapeERE(text string) string { return ereSpecial.ReplaceAllString(text, `\$0`) }
