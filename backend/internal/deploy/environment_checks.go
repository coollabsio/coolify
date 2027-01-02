package deploy

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/envvars"
	"app/internal/sqltext"
	"app/models"
)

const (
	attachedServers = `id IN (SELECT server_id FROM additional_destinations WHERE application_id=$1)`
	invalidKeyRules = "Names must start with a letter or underscore and contain only letters, numbers, underscores, and dots."
)

// validBuildtimeKey is validatedBuildtimeEnvironmentVariableKey(). origin tells the user where the name comes from.
func (d *deployment) validBuildtimeKey(key, origin string) string {
	if validKey(key) {
		return key
	}
	rule := strings.Repeat("-", 40)
	d.warn("%s", rule)
	d.warn("%s", "⚠️ Invalid environment variable name from "+origin+": "+shownKey(key))
	d.warn("Build-time variable names must start with a letter or underscore and contain only letters, numbers, underscores, and dots.")
	d.infoLine("💡 How to fix:")
	if origin == "the Nixpacks plan" {
		d.infoLine("   1. Open nixpacks.toml and check the [variables] section. Quoted keys can contain characters that are not valid environment variable names.")
		d.infoLine("   2. Rename the key to a plain name like MY_VARIABLE (no spaces, shell syntax, or command substitutions).")
		d.suggestShellKey(key)
		d.infoLine("   3. Commit, push, and redeploy.")
		d.infoLine("Docs: https://nixpacks.com/docs/configuration/file")
	} else {
		d.infoLine("   Rename the environment variable to use only letters, numbers, and underscores, then redeploy.")
		d.suggestShellKey(key)
	}
	d.warn("%s", rule)
	thrown := loggedFailure("Invalid environment variable name from " + origin + ": " + shownKey(key) + ". " + invalidKeyRules)
	thrown.previous = &exception{message: "Invalid build-time environment variable key."}
	throw(thrown)
	return ""
}

// suggestShellKey is logSuggestedShellEnvironmentVariableKey().
func (d *deployment) suggestShellKey(key string) {
	if suggested := strings.ReplaceAll(key, ".", "_"); suggested != key && shellKeyPattern.MatchString(suggested) {
		d.infoLine("   Suggested name: " + shownKey(suggested))
	}
}

// hasAdditionalServers is $application->additional_servers()->exists().
func (d *deployment) hasAdditionalServers() (found bool) {
	d.tx(func(u *apiwrite.Unit) (err error) {
		found, err = models.Exists[models.Server](u.Ctx, attachedServers, d.application.ID())
		return err
	})
	return found
}

// warnAboutVolumesOnMultipleServers: older applications can have volumes and several servers, which new ones cannot. Some
// accept separate data on each server, so the deployment continues.
func (d *deployment) warnAboutVolumesOnMultipleServers() {
	if d.pullRequest != 0 || !d.hasAdditionalServers() {
		return
	}
	var stored bool
	d.tx(func(u *apiwrite.Unit) (err error) {
		stored, err = models.Exists[models.LocalPersistentVolume](u.Ctx, "resource_id=$1 AND resource_type=$2", d.application.ID(), d.application.Model.Class)
		return err
	})
	if stored {
		d.warn("Warning: This application uses multiple servers and has persistent storage. Volumes are not shared between servers, so each server has its own data.")
	}
}

// warnAboutMixedProxiesOnMultipleServers: the proxy labels are generated for the primary server.
func (d *deployment) warnAboutMixedProxiesOnMultipleServers() {
	if d.pullRequest != 0 {
		return
	}
	var primary, attached []*models.Server
	d.tx(func(u *apiwrite.Unit) (err error) {
		if attached, err = models.List[models.Server](u.Ctx, "ctid", attachedServers, d.application.ID()); err != nil || len(attached) == 0 {
			return err
		}
		primary, err = models.List[models.Server](u.Ctx, "id", "id=(SELECT server_id FROM "+sqltext.Name(apiwrite.Destination(d.application.Text("destination_type")).Table)+" WHERE id=$1)", d.application.Raw("destination_id"))
		return err
	})
	if len(primary) == 0 {
		return
	}
	proxy := func(server *models.Server) string {
		attributes, _ := server.Proxy.Decode().(*apiwrite.Map)
		return apiwrite.String(attributes.Get("type"))
	}
	routes := func(kind string) bool { return kind == "TRAEFIK" || kind == "CADDY" }
	own := proxy(primary[0])
	for _, server := range attached {
		other, name := proxy(server), server.Name
		if routes(own) && routes(other) && own != other {
			d.warn("%s", "Warning: The primary server uses "+own+" and "+name+" uses "+other+". All servers of an application must use the same proxy, because they share the same proxy labels. The domains of this application will not work through the proxy on "+name+".")
		}
	}
}

// ensureRegistryImageForMultipleServers: without a registry image, each server builds its own image, so the servers can
// run different code.
func (d *deployment) ensureRegistryImageForMultipleServers() {
	if d.pullRequest == 0 && d.buildPack != "dockercompose" && d.registryImage() == "" && d.hasAdditionalServers() {
		throw(failure("Before deploying to multiple servers, you must set a Docker image in the General tab. More information: https://coolify.io/docs/knowledge-base/server/multiple-servers"))
	}
}

// ensureImageForBuildServer repeats the check of the queue, because the image name can go while the deployment waits.
func (d *deployment) ensureImageForBuildServer() {
	var missing *deployqueue.MissingImage
	d.tx(func(u *apiwrite.Unit) (err error) {
		missing, err = deployqueue.CheckImage(u, d.applicationModel(), d.server.ID, d.pullRequest)
		return err
	})
	if missing != nil {
		throw(failure("%s", missing.Message))
	}
}

// ensureRegistryImageIsNotShared: two applications that build the same image name overwrite each other's tags.
func (d *deployment) ensureRegistryImageIsNotShared() {
	if d.restartOnly || d.isAdditionalServer {
		return
	}
	var message string
	d.tx(func(u *apiwrite.Unit) (err error) {
		message, err = application.SharedImage(u, d.application, d.team)
		return err
	})
	if message != "" {
		throw(failure("%s", message))
	}
}

// passesBuildVariables is deploymentPassesBuildtimeVariables(). Only Docker image deployments never build.
func (d *deployment) passesBuildVariables() bool { return d.buildPack != "dockerimage" }

// validateEnvironmentVariableKeys is validateDeploymentEnvironmentVariableKeys(). Build-time names go into shell and
// Docker commands, so they must be valid when the deployment builds. Runtime names only go into the .env file, so older
// names that new variables cannot have keep working, unless they would break a line of the file.
func (d *deployment) validateEnvironmentVariableKeys(buildsImage bool) {
	builds := d.passesBuildVariables()
	for _, variable := range d.ownVariables(storedOrder, "") {
		key := variable.Key
		if validKey(key) {
			continue
		}
		inBuild := variable.IsBuildtime
		if key == "" || strings.ContainsAny(key, "=\n\r\x00") || inBuild && builds && buildsImage && !legacyKeyPattern.MatchString(key) {
			d.validBuildtimeKey(key, "the deployment environment")
		}
		d.warnAboutLegacyKey(key, inBuild, variable.IsRuntime, builds)
	}
}

func (d *deployment) warnAboutLegacyKey(key string, inBuild, atRuntime, builds bool) {
	name := shownKey(key)
	if inBuild && builds {
		end := "."
		if atRuntime {
			end = ", but is still passed to the container."
		}
		d.warn("%s", "⚠️ Build-time variable "+name+" uses a name that new variables cannot use. It is skipped during the build"+end)
	} else {
		if inBuild {
			d.warn("%s", "⚠️ Build-time variable "+name+" uses a name that new variables cannot use. This deployment does not build an image, so it is not used as a build-time variable. Rename it before you use it in a build.")
		}
		if atRuntime {
			d.warn("%s", "⚠️ Runtime variable "+name+" uses a name that new variables cannot use. It is still passed to the container, but shell scripts cannot read it.")
		}
		if !inBuild && !atRuntime {
			d.warn("%s", "⚠️ Variable "+name+" uses a name that new variables cannot use. This deployment does not use it.")
		}
	}
	d.infoLine("   Suggested name: " + shownKey(suggestedKey(key)))
}

// ensureWebhookPreviewDeploymentsAreEnabled: production values are withheld from a fork only while both settings are on,
// so a queued preview that starts after one was turned off would get them.
func (d *deployment) ensureWebhookPreviewDeploymentsAreEnabled() {
	if d.pullRequest == 0 || !d.row.IsWebhook {
		return
	}
	if !d.setting.IsPreviewDeploymentsEnabled {
		throw(failure("Preview deployments were disabled after the webhook queued this deployment, so it did not start."))
	}
	if !d.sameRepository() && !d.setting.IsPrDeploymentsPublicEnabled {
		throw(failure("Public PR deployments were disabled after the webhook queued this preview of a fork, so it did not start."))
	}
}

// previewUsesProductionValues: public pull requests can run code of a fork, so they get no production values. A preview
// from before v4.5.1 keeps them.
func (d *deployment) previewUsesProductionValues() bool {
	public := d.setting.IsPreviewDeploymentsEnabled && d.setting.IsPrDeploymentsPublicEnabled
	return d.setting.UseProductionValuesInPreviews && !public || d.preview != nil && d.preview.KeepsProductionValues
}

// previewGetsProductionFallback is previewGetsProductionRuntimeFallback(): with at least one runtime preview variable, a
// preview gets the production runtime variables that have no preview variable.
func (d *deployment) previewGetsProductionFallback() bool {
	return d.pullRequest != 0 && d.previewUsesProductionValues() && len(d.variables(true, storedOrder, notBuildOnlyControl+" AND is_runtime")) > 0
}

// previewIDsWithProductionValues is previewVariableIdsWithProductionValues(): the preview variables that this preview
// does not get, because they still have the production value.
func (d *deployment) previewIDsWithProductionValues() map[int64]bool {
	if d.withheldPreviewIDs != nil {
		return d.withheldPreviewIDs
	}
	ids := map[int64]bool{}
	if d.pullRequest != 0 && !d.previewUsesProductionValues() {
		withValue := func(preview bool) []*models.EnvironmentVariable {
			return slices.DeleteFunc(d.variables(preview, storedOrder, ""), func(variable *models.EnvironmentVariable) bool {
				value := d.storedValue(variable)
				return value == nil || php.Blank(*value)
			})
		}
		production := map[string]*models.EnvironmentVariable{}
		for _, variable := range withValue(false) {
			production[variable.Key] = variable
		}
		previews := withValue(true)
		d.withOwner(func(owner *envvars.Owner) error {
			for _, variable := range previews {
				same := variable.IsProductionValueCopy
				if other := production[variable.Key]; !same && other != nil {
					var err error
					if same, err = owner.HasSameValue(variable, other); err != nil {
						return err
					}
				}
				if same {
					ids[variable.ID] = true
				}
			}
			return nil
		})
	}
	d.withheldPreviewIDs = ids
	return ids
}

// warnAboutPreviewVariablesNotPassed logs the variables that this preview does not get.
func (d *deployment) warnAboutPreviewVariablesNotPassed() {
	if d.pullRequest == 0 {
		return
	}
	previews, withheld := d.variables(true, storedOrder, ""), d.previewIDsWithProductionValues()
	var skipped []string
	for _, variable := range previews {
		if withheld[variable.ID] && !d.generatedByCompose(variable) {
			skipped = append(skipped, variable.Key)
		}
	}
	if len(skipped) > 0 {
		d.warn("%s", "⚠️ Public PR deployments are on or \"Use production values in previews\" is off, so this preview does not get the preview variables that still have the production value: "+strings.Join(skipped, ", "))
		d.infoLine("   To use them, give them a preview value in Environment Variables > Preview Deployments.")
	}
	fallback := d.previewGetsProductionFallback()
	var missing []string
	for _, variable := range d.variables(false, storedOrder, "") {
		key, atRuntime := variable.Key, variable.IsRuntime
		if hasKey(previews, key) || d.generatedByCompose(variable) {
			continue
		}
		switch {
		case atRuntime && !fallback:
			missing = append(missing, key)
		case variable.IsBuildtime && d.passesBuildVariables():
			if atRuntime {
				key += " (at build time)"
			}
			missing = append(missing, key)
		}
	}
	missing = slices.DeleteFunc(missing, func(key string) bool { return !php.Truthy(key) })
	if len(missing) > 0 {
		d.warn("%s", "⚠️ These production variables have no preview variable, so this preview does not get them: "+strings.Join(missing, ", "))
		d.infoLine("   To use them, add them in Environment Variables > Preview Deployments.")
	}
}

// withoutLegacyKeys is withoutLegacyEnvironmentVariableKeys(). validateEnvironmentVariableKeys() warns about them.
func (d *deployment) withoutLegacyKeys(variables []*models.EnvironmentVariable) []*models.EnvironmentVariable {
	return slices.DeleteFunc(slices.Clone(variables), func(variable *models.EnvironmentVariable) bool { return !validKey(variable.Key) })
}

// withoutDottedVariables is withoutDottedBuildVariables(). Nixpacks and Railpack cut a name at the first dot, and dash
// drops names with a dot from the environment.
func (d *deployment) withoutDottedVariables(variables *php.Array, builder string) *php.Array {
	kept := variables.Filter(func(key, _ any) bool { return !strings.Contains(php.String(key), ".") })
	if kept.Len() == variables.Len() {
		return variables
	}
	for _, key := range variables.StringKeys() {
		if strings.Contains(key, ".") {
			d.warn("%s", "⚠️ Build-time variable "+shownKey(key)+" has a dot in its name, which "+builder+" cannot pass to the build. It is skipped during the build, but is still passed to the container.")
			d.suggestShellKey(key)
		}
	}
	d.infoLine("   If the build needs the value, rename the variable. Otherwise, disable \"Available at Buildtime\" for it.")
	return kept
}
