package serverupdates

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// RiskLabels tell what an update of a risky package does.
var RiskLabels = map[string]string{
	"docker": "Restarts Docker and the running containers",
	"kernel": "Needs a reboot to apply",
	"system": "Restarts core system services",
}

func objects(value any) (out []*object) {
	rows, _ := value.([]any)
	for _, row := range rows {
		if row, ok := row.(*object); ok {
			out = append(out, row)
		}
	}
	return out
}

func firstWhere(rows []*object, key, value string) *object {
	for _, row := range rows {
		if row.Get(key) == any(value) {
			return row
		}
	}
	return nil
}

// FixingUpdates are the updates of the last check that update a package: its own update, or for a kernel package the
// updates of the kernel packages with the same flavor.
func FixingUpdates(name string, result *apiwrite.Map) []*apiwrite.Map {
	manager := result.Get("package_manager")
	if FullUpgradeOnly(manager) {
		return nil
	}
	updates := objects(result.Get("updates"))
	if own := firstWhere(updates, "package", name); own != nil {
		return []*object{own}
	}
	wanted := kernelFlavor(name)
	if wanted == "" || riskOf(apiwrite.String(manager), name) != "kernel" {
		return nil
	}
	var fixing []*object
	for _, update := range updates {
		if update.Get("risk") == "kernel" && kernelFlavor(pkg(update)) == wanted {
			fixing = append(fixing, update)
		}
	}
	return fixing
}

var (
	versionedKernel = regexp.MustCompile(`^linux-.*?-[0-9]+\.[0-9]+\.[0-9]+[^-]*(?:-[0-9]+)?-([a-z].*)$`)
	metaKernel      = regexp.MustCompile(`^linux-(?:(?:signed-|unsigned-)?image-|headers-|modules-(?:extra-)?|tools-)?([a-z][a-z0-9-]*?)(?:-(?:hwe|lts)-[0-9.]+(?:-edge)?)?$`)
)

// kernelFlavor is the flavor of a Debian or Ubuntu kernel package, so that an update of another flavor (linux-aws for a
// generic kernel) is not the fix. It is "" for a name without a flavor.
func kernelFlavor(name string) string {
	found := versionedKernel.FindStringSubmatch(name)
	if found == nil {
		found = metaKernel.FindStringSubmatch(name)
	}
	switch {
	case found == nil:
		return ""
	case found[1] == "virtual":
		return "generic"
	}
	return found[1]
}

// Kernels are the kernels of the last check. Boot is the one that starts next, when the check knows it.
type Kernels struct {
	Running   string
	Boot      *apiwrite.Map
	installed []*object
}

// KernelsOf reads the kernels of a check. running overrides the running kernel of the check, unless it is empty.
func KernelsOf(result *apiwrite.Map, running string) Kernels {
	kernels := result.Child("kernels")
	k := Kernels{Running: running, installed: objects(kernels.Get("installed"))}
	if k.Running == "" {
		k.Running, _ = kernels.Get("running").(string)
	}
	if boot, ok := kernels.Get("boot").(string); ok {
		k.Boot = firstWhere(k.installed, "release", boot)
	}
	return k
}

// HasOlder tells whether a kernel older than the running one is installed.
func (k Kernels) HasOlder() bool {
	running := firstWhere(k.installed, "release", k.Running)
	if running == nil || running.Get("version") == nil {
		return false
	}
	for _, kernel := range k.installed {
		if phpvalue.CompareVersions(apiwrite.String(kernel.Get("version")), apiwrite.String(running.Get("version"))) < 0 {
			return true
		}
	}
	return false
}

func withoutEpoch(version any) string { return epoch.ReplaceAllString(apiwrite.String(version), "") }

// Status is the kernel state of a vulnerable package: "fixed_after_reboot" when it belongs to the running kernel and the
// kernel that starts next has the fix, "runs_after_reboot" when it belongs to the kernel that starts next, or "".
func (k Kernels) Status(name, version string, fixedIn *string) string {
	var owner *object
	for _, kernel := range k.installed {
		// Debian kernel packages have the release in the name, RPM kernel packages the version of the kernel.
		if strings.HasSuffix(name, "-"+apiwrite.String(kernel.Get("release"))) ||
			strings.HasPrefix(name, "kernel") && withoutEpoch(version) == withoutEpoch(kernel.Get("version")) {
			owner = kernel
			break
		}
	}
	if owner == nil || firstWhere(k.installed, "release", k.Running) == nil || k.Boot == nil || k.Boot.Get("release") == any(k.Running) {
		return ""
	}
	if owner.Get("release") != any(k.Running) {
		if owner.Get("release") == k.Boot.Get("release") {
			return "runs_after_reboot"
		}
		return ""
	}
	if fixedIn != nil && phpvalue.CompareVersions(withoutEpoch(k.Boot.Get("version")), withoutEpoch(*fixedIn)) >= 0 {
		return "fixed_after_reboot"
	}
	return ""
}
