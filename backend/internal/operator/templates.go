package operator

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/config"
	"app/internal/phpvalue"
)

func init() {
	add(Command{Name: "generate:services", Offline: true,
		Help: "Write templates/service-templates*.json from templates/compose of the checkout in COOLIFY_ROOT (for contributors)", Run: generateServices})
}

var templateSetting = regexp.MustCompile(`(?m)^#(.*?):(.*)$`)

func generateServices(c *Console) error {
	root := config.Get().Paths.Root
	var files []string
	for _, pattern := range []string{"*.yaml", "*.yml"} {
		found, err := filepath.Glob(filepath.Join(root, "templates/compose", pattern))
		if err != nil {
			return err
		}
		files = append(files, found...)
	}
	if len(files) == 0 {
		return c.Fail("%s has no templates/compose. Set COOLIFY_ROOT to a checkout of Coolify.", root)
	}
	latest, older := php.NewArray(), php.NewArray()
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		settings := map[string]string{}
		for _, line := range templateSetting.FindAllStringSubmatch(string(content), -1) {
			settings[phpvalue.Trim(line[1])] = phpvalue.Trim(line[2])
		}
		name := filepath.Base(file)
		if templateFlag(settings["ignore"]) {
			c.Line("Ignoring %s", name)
			continue
		}
		c.Line("Processing %s", name)
		updated := lastCommit(c, root, "templates/compose/"+name)
		key := strings.TrimSuffix(name, filepath.Ext(name))
		// Coolify before SERVICE_URL reads the second file.
		for _, target := range []struct {
			all    *php.Array
			rename func(string) string
		}{{latest, func(text string) string { return text }}, {older, func(text string) string { return strings.ReplaceAll(text, "SERVICE_URL", "SERVICE_FQDN") }}} {
			entry, err := templateEntry(filepath.Dir(file), name, string(content), settings, updated, target.rename)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			target.all.Set(key, entry)
		}
	}
	for name, all := range map[string]*php.Array{"service-templates-latest.json": latest, "service-templates.json": older} {
		var out bytes.Buffer
		if err := json.Indent(&out, []byte(strings.ReplaceAll(php.EncodeJSON(all), `\/`, "/")), "", "    "); err != nil {
			return err
		}
		out.WriteByte('\n')
		if err := os.WriteFile(filepath.Join(root, "templates", name), out.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func templateEntry(directory, name, content string, settings map[string]string, updated any, rename func(string) string) (*php.Array, error) {
	document, err := yaml.Parse(rename(content), 1024)
	if err != nil {
		return nil, err
	}
	optional := func(key string, fallback any) any {
		if value, ok := settings[key]; ok {
			return value
		}
		return fallback
	}
	documentation := "https://coolify.io/docs"
	if value := settings["documentation"]; strings.TrimSpace(value) != "" {
		address, _, _ := strings.Cut(value, "#")
		separator := "?"
		if strings.Contains(address, "?") {
			separator = "&"
		}
		documentation = address + separator + "utm_source=coolify.io" + value[len(address):]
	}
	entry := php.Map(
		"documentation", documentation,
		"slogan", optional("slogan", apiwrite.Headline(name)),
		"compose", base64.StdEncoding.EncodeToString([]byte(yaml.Dump(document, yaml.Options{Inline: 10, Indent: 2}))),
		"tags", templateTags(settings["tags"]),
		"category", optional("category", nil),
		"logo", optional("logo", "svgs/default.webp"),
		"minversion", optional("minversion", "0.0.0"),
		"template_last_updated_at", updated,
	)
	if port := settings["port"]; port != "" && port != "0" {
		entry.Set("port", port)
	}
	if file := settings["env_file"]; file != "" && file != "0" {
		envs, err := os.ReadFile(filepath.Join(directory, file))
		if err != nil {
			return nil, err
		}
		entry.Set("envs", base64.StdEncoding.EncodeToString([]byte(rename(string(envs)))))
	}
	for _, flag := range []string{"amd_only", "arm_only", "outdated"} {
		if templateFlag(settings[flag]) {
			entry.Set(flag, true)
		}
	}
	return entry, nil
}

func templateFlag(value string) bool {
	return slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(value))
}

// templateTags keeps the position of each tag, because PHP does: a gap makes an object of the list.
func templateTags(text string) any {
	tags := php.NewArray()
	for i, tag := range strings.Split(phpvalue.ASCIILower(text), ",") {
		if tag = phpvalue.Trim(tag); tag != "" && tag != "0" {
			tags.Set(i, tag)
		}
	}
	if tags.Len() == 0 {
		return nil
	}
	return tags
}

// lastCommit is nil for a file without a commit and outside a repository.
func lastCommit(c *Console, root, file string) any {
	command := exec.CommandContext(c, "git", "log", "-1", "--format=%cI", "--", file)
	command.Dir = root
	out, err := command.Output()
	if text := strings.TrimSpace(string(out)); err == nil && text != "" {
		return text
	}
	return nil
}
