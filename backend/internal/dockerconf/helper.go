// Package dockerconf builds the Docker commands and files that applications,
// services and databases share. It ports parts of bootstrap/helpers/docker.php.
package dockerconf

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"app/internal/config"
	"app/internal/vulnerabilities"
)

// Querier is a database or a transaction.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Dev is isDev().
func Dev() bool { return config.Get().Local() }

var volumeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// DevHostPath is devHostDockerPath(): in development, the testing host uses the Docker daemon of the machine, which sees
// the files of Coolify in a volume.
func DevHostPath(ip, file string) string {
	if !Dev() || ip != "coolify-testing-host" {
		return file
	}
	volumes := config.Get().Development
	for _, mount := range [][3]string{{"/data/coolify/backups", volumes.BackupsVolume, "coolify_dev_backups_data"}, {"/data/coolify", volumes.DataVolume, "coolify_dev_coolify_data"}} {
		if rest, ok := strings.CutPrefix(file, mount[0]); ok && (rest == "" || rest[0] == '/') {
			volume := mount[1]
			if !volumeName.MatchString(volume) {
				volume = mount[2]
			}
			return "/var/lib/docker/volumes/" + volume + "/_data" + rest
		}
	}
	return file
}

// HelperImage is coolifyHelperImage() with the tag of getHelperVersion(). root is
// Laravel's base_path(), and by default the parent directory as in internal/live.
func HelperImage(ctx context.Context, db Querier, root string) (string, error) {
	version, err := pinnedHelper(root)
	if err != nil {
		return "", err
	}
	var registry, fetched, dev sql.NullString
	err = db.QueryRowContext(ctx, "SELECT docker_registry_url,helper_version,dev_helper_version FROM instance_settings WHERE id=0").Scan(&registry, &fetched, &dev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if Dev() && filled(dev.String) {
		version = dev.String
	} else if filled(fetched.String) && vulnerabilities.CompareVersions(fetched.String, version) > 0 {
		version = fetched.String
	}
	images := config.Get().Images
	usual := images.Registry + "/coollabsio/coolify-helper"
	if image := images.Helper; image != "" && image != usual {
		return image + ":" + version, nil
	}
	return cmp.Or(registry.String, "docker.io") + "/coollabsio/coolify-helper:" + version, nil
}

// filled is !empty().
func filled(s string) bool { return s != "" && s != "0" }

// pinnedHelper is the version of the first helper in upstream.json.
func pinnedHelper(root string) (string, error) {
	file, err := os.Open(filepath.Join(cmp.Or(root, ".."), "upstream.json"))
	if err != nil {
		return "", err
	}
	defer file.Close()
	var upstream struct{ Helper json.RawMessage }
	if err := json.NewDecoder(file).Decode(&upstream); err != nil {
		return "", err
	}
	var channels map[string]struct{ Version string }
	if err := json.Unmarshal(upstream.Helper, &channels); err != nil {
		return "", err
	}
	// The first channel in the order of the file, like current().
	decoder := json.NewDecoder(bytes.NewReader(upstream.Helper))
	decoder.Token() // The opening brace.
	key, _ := decoder.Token()
	name, _ := key.(string)
	if channels[name].Version == "" {
		return "", errors.New("upstream.json has no helper version")
	}
	return channels[name].Version, nil
}

// RailpackBuilder is railpackBuilderHelperCommand(): it runs command for the
// Railpack builder in a temporary helper container, then stops the builder when no
// build uses it. localhost tells if the server runs Coolify itself.
func RailpackBuilder(localhost bool, helperImage, command string) string {
	metadata := "$HOME/.docker/buildx"
	if Dev() && localhost {
		metadata = "coolify-buildx"
	}
	return "docker run --rm -v " + metadata + ":/root/.docker/buildx -v /var/run/docker.sock:/var/run/docker.sock " + helperImage + " bash -c '" + RailpackLocked(command) + "' 2>/dev/null || true"
}

// RailpackLocked is railpackBuilderLockedScript(): it runs command while it holds the lock of the Railpack
// builder, then stops the builder when no other process uses it.
func RailpackLocked(command string) string {
	return "exec 9>/root/.docker/buildx/coolify-railpack.lock; if flock -s 9; then :; else exit $?; fi; " +
		command + "; status=$?; " +
		"if flock -n -x 9; then DOCKER_CONFIG=/root/.docker docker buildx stop coolify-railpack >/dev/null 2>&1; fi; " +
		"exit $status"
}

// RailpackBootstrap is railpackBuilderBootstrapScript(): it starts the Railpack builder and waits until it accepts
// connections. Run it inside RailpackLocked, so that no other process stops the builder after it starts.
const RailpackBootstrap = "exec 8>/root/.docker/buildx/coolify-railpack-bootstrap.lock; flock -x 8; " +
	"DOCKER_CONFIG=/root/.docker docker buildx inspect --bootstrap coolify-railpack >/dev/null 2>&1; " +
	"flock -u 8"
