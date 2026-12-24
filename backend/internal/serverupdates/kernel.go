package serverupdates

import (
	"regexp"

	"app/internal/phpvalue"
)

var (
	debianKernel  = regexp.MustCompile(`^linux-.*?-([0-9]+\.[0-9]+(?:\.[0-9]+)?-[0-9]+)(?:-|$)`)
	kernelRelease = regexp.MustCompile(`^([0-9]+\.[0-9]+(?:\.[0-9]+)?-[0-9]+)`)
	suseRelease   = regexp.MustCompile(`^(.+)-[a-z][a-z0-9_]*$`)
	suseRebuild   = regexp.MustCompile(`\.[0-9]+$`)
	architecture  = regexp.MustCompile(`\.[^.]+$`)
)

// IsOtherKernelPackage reports a package of an installed kernel that the server does not run. The release is the output of uname -r.
func IsOtherKernelPackage(name, version, release string) bool {
	if !phpvalue.Filled(release) {
		return false
	}
	if installed := debianKernel.FindStringSubmatch(name); installed != nil {
		running := kernelRelease.FindStringSubmatch(release)
		return running != nil && installed[1] != running[1]
	}
	if riskOf("dnf", name) != "kernel" && riskOf("zypper", name) != "kernel" {
		return false
	}
	version = epoch.ReplaceAllString(version, "")
	if suse := suseRelease.FindStringSubmatch(release); suse != nil {
		return suseRebuild.ReplaceAllString(version, "") != suse[1]
	}
	return version != architecture.ReplaceAllString(release, "")
}
