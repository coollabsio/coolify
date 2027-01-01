package deploy

import (
	"strings"

	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/deployqueue"
	"app/internal/phpvalue"
)

// envFile is $lines->implode("\n").
func envFile(lines *php.Array) string {
	texts := make([]string, 0, lines.Len())
	for _, line := range lines.Values() {
		texts = append(texts, php.String(line))
	}
	return strings.Join(texts, "\n")
}

// debugFileKeys is logEnvironmentFileKeys(): the names in a file, without their values, on a development instance.
func (d *deployment) debugFileKeys(path string, lines *php.Array) {
	if !config.Get().Local() {
		return
	}
	var keys []string
	for _, line := range lines.Values() {
		key, _, _ := strings.Cut(php.String(line), "=")
		keys = append(keys, key)
	}
	d.hiddenLine("[DEBUG] Variable names in " + path + ": " + strings.Join(keys, ", "))
}

// onMainServer runs a step where the application runs, also while a build server builds.
func (d *deployment) onMainServer(step func()) {
	if !d.useBuildServer {
		step()
		return
	}
	d.server = d.mainServer
	step()
	d.server = d.buildServer
}

// saveRuntimeEnvironment is save_runtime_environment_variables(). It runs after the build, because the file has
// variables that are only for the runtime. Each write first removes the file: "docker cp" can copy a symlink of the
// repository to this name.
func (d *deployment) saveRuntimeEnvironment() *php.Array {
	lines := d.runtimeVariables()
	compose := d.buildPack == "dockercompose"
	file, mainFile := d.configurationDir+"/.env", d.configurationDir+"/.env-main"
	remove := command{text: "rm -f " + file, hidden: true}
	if lines.Len() == 0 {
		if !compose && d.buildPack != "dockerimage" {
			remove.ignoreErrors = true
			d.onMainServer(func() { d.run(remove) })
			if d.useBuildServer {
				d.run(remove)
			}
			return lines
		}
		// The Compose file of these build packs always names the .env file.
		d.line("Creating empty .env file (no environment variables defined).")
		d.cmd(d.inHelper("rm -f " + d.workdir + "/.env && touch " + d.workdir + "/.env"))
		d.onMainServer(func() {
			d.run(remove, command{text: "touch " + file})
			if compose && d.pullRequest == 0 {
				d.cmd("rm -f -- " + mainFile + " && touch -- " + mainFile)
			}
		})
		return lines
	}
	content := phpvalue.Base64(envFile(lines))
	d.hiddenLine("Creating .env file with runtime variables for container.")
	d.run(command{text: d.inHelper("rm -f " + d.workdir + "/.env && echo '" + content + "' | base64 -d | tee " + d.workdir + "/.env > /dev/null"), skipLog: true})
	d.debugFileKeys(d.workdir+"/.env", lines)
	d.onMainServer(func() {
		d.run(remove, command{text: "echo '" + content + "' | base64 -d | tee " + file + " > /dev/null", skipLog: true})
		if compose && d.pullRequest == 0 {
			d.cmd("rm -f -- " + mainFile + " && cp -- " + file + " " + mainFile)
		}
	})
	return lines
}

// saveBuildtimeEnvironment is save_buildtime_environment_variables(). nil reads the variables. Bash cannot source a name
// with a dot, so then a launcher passes these variables with env.
func (d *deployment) saveBuildtimeEnvironment(variables *php.Array) {
	if variables == nil {
		variables = d.buildtimeVariables()
	}
	plain, dotted := php.NewArray(), php.NewArray()
	for _, line := range variables.Values() {
		key, _, _ := strings.Cut(php.String(line), "=")
		if shellKeyPattern.MatchString(key) {
			plain.Append(line)
		} else {
			dotted.Append(line)
		}
	}
	write := func(path, content string) {
		d.run(command{text: d.inHelper("echo '" + phpvalue.Base64(content) + "' | base64 -d | tee " + path + " > /dev/null"), skipLog: true})
	}
	d.useBuildtimeLauncher = dotted.Len() > 0
	if !d.useBuildtimeLauncher {
		if variables.Len() > 0 {
			d.hiddenLine("Creating build-time .env file in /artifacts (outside Docker context).")
			write(buildTimeEnvPath, envFile(variables))
			d.debugFileKeys(buildTimeEnvPath, variables)
			return
		}
		switch d.buildPack {
		case "dockercompose", "dockerfile", "railpack", "nixpacks":
			d.hiddenLine("Creating empty build-time .env file in /artifacts (no build-time variables defined).")
			d.cmd(d.inHelper("touch " + buildTimeEnvPath))
		}
		return
	}
	launcher := "#!/bin/bash\nset -a\nsource " + buildTimeShellEnvPath + "\nset +a\nexec env \\\n"
	for _, line := range dotted.Values() {
		launcher += "    " + php.String(line) + " \\\n"
	}
	launcher += "    \"$@\"\n"
	d.hiddenLine("Creating build-time environment files in /artifacts (outside Docker context).")
	write(buildTimeEnvPath, envFile(variables))
	write(buildTimeShellEnvPath, envFile(plain))
	write(buildTimeEnvLauncher, launcher)
	d.cmd(d.inHelper("chmod 700 " + buildTimeEnvLauncher))
}

// warningLine adds a line of type warning.
func (d *deployment) warningLine(text string) {
	d.entry(deployqueue.Entry{Text: text, Kind: "warning"})
}
