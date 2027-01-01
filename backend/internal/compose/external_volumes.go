package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// isExternalVolume is isComposeExternalVolume().
func isExternalVolume(declaration any) bool {
	array, ok := declaration.(*php.Array)
	if !ok || !array.Has("external") {
		return false
	}
	external := array.Get("external")
	return php.IsArray(external) ||
		slices.Contains([]string{"1", "true", "on", "yes"}, phpvalue.ASCIILower(phpvalue.Trim(php.String(external))))
}

// externalVolume returns the declaration of an external volume, or nil.
func externalVolume(volumes *php.Array, source string) *php.Array {
	declaration := volumes.Get(source)
	if !isExternalVolume(declaration) {
		return nil
	}
	checkExternalVolume(source, declaration.(*php.Array))
	return declaration.(*php.Array)
}

// externalVolumeName is the name of the volume in Docker.
func externalVolumeName(key string, declaration *php.Array) string {
	if name := declaration.Get("name"); name != nil {
		return text(name)
	}
	if name := get(declaration, "external", "name"); name != nil {
		return text(name)
	}
	return key
}

// usesExternalVolume is useComposeExternalVolumeAsWritten(). A resource that
// already stores data in its own volume keeps that volume and gets a warning.
func (p *parser) usesExternalVolume(owner *Storages, volumes *php.Array, source, ownName string) bool {
	declaration := externalVolume(volumes, source)
	if declaration == nil {
		return false
	}
	if ownName == source || owner.volume(ownName) == nil {
		return true
	}
	dockerVolume := externalVolumeName(source, declaration)
	external := "external"
	if dockerVolume != source {
		external = "external (Docker volume '" + dockerVolume + "')"
	}
	p.warn("Volume '" + source + "' is declared as " + external + ", but Coolify still uses '" + ownName +
		"' because this resource used it before. To use the external volume, copy your data into it and delete the storage entry '" + ownName + "', then redeploy.")
	return false
}

var volumeNameVariable = regexp.MustCompile(`\$\{(` + namePattern + `)(?:(:?)(-)([A-Za-z0-9._-]*))?\}|\$(` + namePattern + `)`)

// resolveVolumeName is resolveComposeExternalVolumeName(). ok is false when the result is not a volume name.
func resolveVolumeName(name string, values map[string]*string) (resolved string, ok bool) {
	resolved = volumeNameVariable.ReplaceAllStringFunc(name, func(reference string) string {
		match := volumeNameVariable.FindStringSubmatch(reference)
		value := values[match[1]+match[5]]
		if match[3] != "" && (value == nil || (match[2] == ":" && *value == "")) {
			return match[4]
		}
		return phpvalue.OrEmpty(value)
	})
	return resolved, dockerName.MatchString(resolved)
}

// saveExternalVolume is saveComposeExternalVolumeStorage().
func (p *parser) saveExternalVolume(owner *Storages, key string, declaration *php.Array, mountPath string) {
	name := externalVolumeName(key, declaration)
	if hasNameVariables(name) {
		values := make(map[string]*string)
		for _, variable := range p.variables(false) {
			values[variable.Key] = p.realValue(variable)
		}
		resolved, ok := resolveVolumeName(name, values)
		if !ok {
			return
		}
		name = resolved
	}
	p.saveVolume(owner, name, mountPath).IsExternal = true
}

// renamedVolume is composeRenamedVolumeDeclarationFor(): the declaration of
// the volume under the name that Coolify gives it.
func renamedVolume(declaration any, name string, ignoreDriverOptions, isPreview bool) *php.Array {
	renamed := php.NewArray()
	if array, ok := declaration.(*php.Array); ok && !ignoreDriverOptions {
		renamed = array.Clone()
	}
	renamed.Delete("external")
	renamed.Delete("name")
	renamed.Set("name", name)
	if isPreview && !php.Blank(get(renamed, "driver_opts", "device")) && get(renamed, "driver_opts", "type") != "tmpfs" {
		renamed.Delete("driver_opts")
	}
	return renamed
}

func isNetworkVolume(declaration any) bool {
	kind := get(declaration, "driver_opts", "type")
	return kind == "cifs" || kind == "nfs"
}

func (s *Storages) volume(name string) *Volume {
	for _, volume := range s.Volumes {
		if volume.Name == name {
			return volume
		}
	}
	return nil
}

// saveVolume adds the row of a volume, or changes its mount path.
func (p *parser) saveVolume(owner *Storages, name, mountPath string) *Volume {
	volume := owner.volume(name)
	if volume == nil {
		volume = &Volume{Name: name, PreviewSuffix: true}
		owner.Volumes = append(owner.Volumes, volume)
		p.record(Created, volume)
	}
	volume.MountPath = "/" + strings.TrimLeft(phpvalue.StrTrim(mountPath), "/")
	return volume
}
