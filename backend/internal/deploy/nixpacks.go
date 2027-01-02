package deploy

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/deployqueue"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// generateNixpacksConfiguration is generate_nixpacks_confs().
func (d *deployment) generateNixpacksConfiguration() {
	plan := d.nixpacksPlanCommand()
	d.line("%s", "Generating nixpacks configuration with: "+plan)
	d.run(
		command{text: d.inHelper(plan), save: "nixpacks_plan", hidden: true},
		command{text: d.inHelper("nixpacks detect " + d.workdir), save: "nixpacks_type", hidden: true},
	)
	if output, printed := d.saved["nixpacks_type"]; printed {
		if d.nixpacksType = phpvalue.Trim(output); d.nixpacksType == "" {
			throw(failure("Nixpacks failed to detect the application type. Please check the documentation of Nixpacks: https://nixpacks.com/docs/providers"))
		}
	}
	output, printed := d.saved["nixpacks_plan"]
	if !printed {
		return
	}
	if d.nixpacksPlan = output; !php.Truthy(output) {
		return
	}
	d.line("%s", "Found application type: "+d.nixpacksType+".")
	d.line("%s", "If you need further customization, please check the documentation of Nixpacks: https://nixpacks.com/docs/providers/"+d.nixpacksType)
	parsed, _ := decodeDocument(output)
	document, _ := parsed.(*php.Array)
	if document == nil {
		document = php.NewArray()
	}

	// Nixpacks needs the variables in the plan to write a Dockerfile that has them.
	d.generateEnvironment()
	variables := document.Array("variables")
	if variables == nil {
		variables = php.NewArray()
	}
	variables = d.withoutDottedVariables(variables.Merge(d.envArgs), "Nixpacks")
	setup := childArray(childArray(document, "phases"), "setup")
	packages := setup.Array("aptPkgs")
	if packages == nil {
		packages = php.NewArray()
	}
	setup.Set("aptPkgs", withCheckTools(packages))
	document.Set("variables", variables)

	if php.Truthy(variables.Get("IS_LARAVEL")) {
		fallback, root := d.laravelVariables()
		variables.Set("NIXPACKS_PHP_FALLBACK_PATH", fallback)
		variables.Set("NIXPACKS_PHP_ROOT_DIR", root)
	}
	switch d.nixpacksType {
	case "elixir":
		d.warnAboutElixirVariables()
	case "node":
		if variables.Get("NIXPACKS_NODE_VERSION") == nil {
			d.line("----------------------------------------")
			d.line("⚠️ NIXPACKS_NODE_VERSION not set. Nixpacks will use Node.js 18 by default, which is EOL.")
			d.line("You can override this by setting NIXPACKS_NODE_VERSION=22 in your environment variables.")
		}
	}
	d.nixpacksPlan, d.nixpacksPlanJSON = prettyJSON(document), document
	shown := d.nixpacksPlan
	if !config.Get().Local() {
		withoutValues := document.Clone()
		withoutValues.Delete("variables")
		shown = prettyJSON(withoutValues)
	}
	d.hiddenLine("Final Nixpacks plan: " + shown)
	if d.nixpacksType == "rust" {
		// The start phase of a Rust image has neither curl nor wget.
		d.tx(func(u *apiwrite.Unit) error {
			if err := d.application.Set("health_check_enabled", false); err != nil {
				return err
			}
			return u.Save(d.application)
		})
	}
}

// nixpacksPlanCommand is nixpacks_build_cmd().
func (d *deployment) nixpacksPlanCommand() string {
	var flags []string
	add := func(key, value string) { flags = append(flags, "--env "+remote.Quote(key+"="+value)) }
	for _, variable := range d.buildVariables(func(v *models.EnvironmentVariable) bool { return controls(v, "NIXPACKS") }) {
		if !variable.unset {
			add(variable.key, variable.value)
		}
	}
	coolify := d.coolifyVariablesFor(true)
	for _, key := range coolify.Keys() {
		if value := coolify.Get(key); value != nil && value != "" {
			add(php.String(key), php.String(value))
		}
	}
	text := "nixpacks plan -f json " + strings.Join(flags, " ")
	for _, option := range [][2]string{{"--build-cmd", "build_command"}, {"--start-cmd", "start_command"}, {"--install-cmd", "install_command"}} {
		if value := d.application.Text(option[1]); php.Truthy(value) {
			text += " " + option[0] + " " + remote.Quote(value)
		}
	}
	return text + " " + d.workdir
}

// controls is `key LIKE 'NIXPACKS_%'`, where _ stands for any character.
func controls(variable *models.EnvironmentVariable, builder string) bool {
	rest, found := strings.CutPrefix(variable.Key, builder)
	return found && rest != ""
}

type buildVariable struct {
	record     *models.EnvironmentVariable
	key, value string
	// unset tells that there was no value before the outer quotes went away. An empty literal value is set.
	unset bool
}

// buildVariables resolves the variables that keep accepts. A preview gets no variable with the value of production.
func (d *deployment) buildVariables(keep func(*models.EnvironmentVariable) bool) []buildVariable {
	return d.resolveForBuild(d.variablesOfBuild(keep))
}

func (d *deployment) variablesOfBuild(keep func(*models.EnvironmentVariable) bool) (list []*models.EnvironmentVariable) {
	var hidden map[int64]bool
	if d.pullRequest != 0 {
		hidden = d.previewIDsWithProductionValues()
	}
	d.tx(func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		all, err := owner.List(d.pullRequest != 0)
		list = slices.DeleteFunc(all, func(v *models.EnvironmentVariable) bool { return hidden[v.ID] || !keep(v) })
		return err
	})
	return list
}

func (d *deployment) resolveForBuild(list []*models.EnvironmentVariable) []buildVariable {
	resolved := make([]buildVariable, len(list))
	d.tx(func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		for i, variable := range list {
			value, err := owner.ResolvedWithServer(variable, &d.mainServer.ID)
			if err != nil {
				return err
			}
			unset := value == ""
			if variable.IsLiteral || variable.IsMultiline {
				value = strings.Trim(value, "'")
			}
			resolved[i] = buildVariable{variable, variable.Key, value, unset}
		}
		return nil
	})
	return resolved
}

// nixpacksPlanVariables is nixpacksPlanOnlyVariables(). The repository can choose these names, so they never become
// variables of the shell that starts the Docker CLI: the build gets each of them as a build argument.
func (d *deployment) nixpacksPlanVariables() *php.Array {
	if d.envArgs.Len() == 0 {
		d.generateEnvironment()
	}
	variables := d.nixpacksPlanJSON.Array("variables")
	if variables == nil {
		return php.NewArray()
	}
	return variables.Filter(func(key, _ any) bool {
		name := php.String(key)
		return !d.envArgs.Has(key) && !strings.HasPrefix(name, "COOLIFY_") && !strings.HasPrefix(name, "SERVICE_")
	})
}

// laravelVariables is laravel_finetunes(). A value is nil or a string.
func (d *deployment) laravelVariables() (fallback, root any) {
	preview := d.pullRequest != 0
	d.tx(func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		// PHP reads both before it creates one.
		names, defaults := []string{"NIXPACKS_PHP_FALLBACK_PATH", "NIXPACKS_PHP_ROOT_DIR"}, []string{"/index.php", "/app/public"}
		found := make([]*models.EnvironmentVariable, len(names))
		for i, name := range names {
			if found[i], err = owner.Find(name, preview); err != nil {
				return err
			}
		}
		values := []*any{&fallback, &root}
		for i, variable := range found {
			if variable == nil {
				created, err := owner.Create(apiwrite.M("key", names[i], "value", defaults[i], "is_preview", preview))
				if err != nil {
					return err
				}
				if variable, err = models.Of[models.EnvironmentVariable](created); err != nil {
					return err
				}
			}
			value, err := envvars.Value(u, variable)
			if err != nil {
				return err
			}
			if value != nil {
				*values[i] = *value
			}
		}
		return nil
	})
	return fallback, root
}

// warnAboutElixirVariables is elixir_finetunes().
func (d *deployment) warnAboutElixirVariables() {
	var missing []string
	d.tx(func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		for _, name := range []string{"MIX_ENV", "SECRET_KEY_BASE", "DATABASE_URL"} {
			variable, err := owner.Find(name, d.pullRequest != 0)
			if err != nil {
				return err
			}
			if variable == nil {
				missing = append(missing, name)
			}
		}
		return nil
	})
	for _, name := range missing {
		d.entry(deployqueue.Entry{Text: name + " environment variable not found.", Error: true})
		d.entry(deployqueue.Entry{Text: "Please add " + name + " environment variable and set it to be build time variable if you facing any issues with the deployment.", Error: true})
	}
}

// withCheckTools adds the tools that a healthcheck needs to a list of packages.
func withCheckTools(packages *php.Array) *php.Array {
	for _, tool := range []string{"curl", "wget"} {
		if !slices.Contains(packages.Values(), any(tool)) {
			packages.Append(tool)
		}
	}
	return packages
}

// childArray is the array at a key. It creates one like data_set().
func childArray(parent *php.Array, key string) *php.Array {
	child := parent.Array(key)
	if child == nil {
		child = php.NewArray()
		parent.Set(key, child)
	}
	return child
}

// decodeDocument is json_decode($text, true) with its error.
func decodeDocument(text string) (any, error) {
	if _, err := apiwrite.Decode([]byte(text)); err != nil {
		return nil, err
	}
	return php.DecodeJSON(text), nil
}

// prettyJSON is json_encode() with JSON_PRETTY_PRINT.
func prettyJSON(value any) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(php.EncodeJSON(value)), "", "    ") != nil {
		return ""
	}
	return out.String()
}
