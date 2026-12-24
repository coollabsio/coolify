package imagescan

import (
	"context"
	"time"

	"app/internal/remote"
)

// Versions are the versions of the scanner images, in the order that the server page shows.
const Versions = "Syft 1.58.0, Grype 0.124.0, regctl 0.12.0"

// Registry is the registry of the scanner images.
func (s *Scanner) Registry() string {
	if s.registry == "ghcr.io" {
		return s.registry
	}
	return "docker.io"
}

// CPUs is the CPU limit of a scan.
func (s *Scanner) CPUs() string { return s.cpus }

// DeleteData removes the package lists, the vulnerability database and the scanner images from the server. Images of both
// registries go, because the registry setting can change after a pull.
func (s *Scanner) DeleteData(ctx context.Context) error {
	refs := ""
	for _, tool := range []string{"syft", "grype", "regctl"} {
		refs += " " + remote.Quote(images[tool]) + " " + remote.Quote("ghcr.io/"+images[tool])
	}
	_, err := s.Run.Run(ctx, s.Server.Server, []string{
		s.removeContainer(),
		"rm -rf " + remote.Quote(baseDir) + " || true",
		"docker volume rm -f " + dbVolume + " >/dev/null 2>&1 || true",
		"docker image rm" + refs + " >/dev/null 2>&1 || true",
	}, remote.Opts{Timeout: 2 * time.Minute})
	return err
}

// ForgetState removes the scanner state of the server page.
func ForgetState(ctx context.Context, cache remote.Cache, server int64) error {
	for _, name := range []string{"", ":failed-step", ":built-at", ":disk-used"} {
		if err := cache.Forget(ctx, PrepareKey(server)+name); err != nil {
			return err
		}
	}
	return nil
}
