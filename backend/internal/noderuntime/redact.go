package noderuntime

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

var (
	secretReference = regexp.MustCompile(`\{\{[\s\v]*(\w+)\.([^{}\s\v]+)[\s\v]*\}\}`)
	secretKey       = regexp.MustCompile(`(?i)PASS|SECRET|TOKEN|KEY|AUTH|CRED|PRIVATE|SALT|SIGN|CERT|DSN|PIN|OTP|SESSION|COOKIE`)
	plainNumber     = regexp.MustCompile(`^[0-9][0-9.:]*$`)
	lineBreak       = regexp.MustCompile(`\r\n|\r|\n`)
)

// workloadSecrets are the values that a command log must hide: locked variables, secret files, and values that
// reference locked shared variables are always hidden; with the setting of the workload, every variable value is hidden.
// PHP EnvironmentVariable::logRedactionSecretsFor() and NodeWorkload::redactLogText().
func workloadSecrets(u *apiwrite.Unit, workload *models.NodeWorkload) (known, locked []string, err error) {
	rec, err := models.Record(u.Ctx, workload)
	if err != nil {
		return nil, nil, err
	}
	owner, err := envvars.OwnerOf(u, rec)
	if err != nil {
		return nil, nil, err
	}
	variables, err := owner.List(false)
	if err != nil {
		return nil, nil, err
	}
	shared, err := models.ListOwned[models.SharedEnvironmentVariable](u.Ctx, owner.Team, "id", "true")
	if err != nil {
		return nil, nil, err
	}
	shownOnce := map[[2]string]bool{}
	for _, variable := range shared {
		if variable.IsShownOnce {
			shownOnce[[2]string{variable.Type, variable.Key}] = true
		}
	}
	redactAll := workload.RedactAllEnvValuesInLogs
	for _, variable := range variables {
		raw, err := envvars.Value(u, variable)
		if err != nil {
			return nil, nil, err
		}
		resolved, err := owner.Resolve(raw, nil, envvars.Everything)
		if err != nil {
			return nil, nil, err
		}
		if resolved == nil || *resolved == "" {
			continue
		}
		values := logRedactionValues(variable, *resolved)
		rawValue := phpvalue.OrEmpty(raw)
		lockedForLogs := variable.IsShownOnce || variable.IsFileSecret || referencesLocked(rawValue, shownOnce)
		if lockedForLogs {
			locked = append(locked, values...)
			continue
		}
		if !redactAll {
			continue
		}
		for _, value := range values {
			if !plainLogValue(variable.Key, value) {
				known = append(known, value)
			}
		}
	}
	if workload.RegistryCredentialID != nil {
		credential, err := models.First[models.RegistryCredential](u.Ctx, "", "id=$1", *workload.RegistryCredentialID)
		if err != nil {
			return nil, nil, err
		}
		if credential != nil {
			password, err := credential.Password.Open(u.Crypt)
			if err != nil {
				return nil, nil, err
			}
			if password != "" {
				locked = append(locked, password)
			}
		}
	}
	return known, locked, nil
}

func referencesLocked(value string, shownOnce map[[2]string]bool) bool {
	for _, match := range secretReference.FindAllStringSubmatch(value, -1) {
		if shownOnce[[2]string{match[1], match[2]}] {
			return true
		}
	}
	return false
}

func logRedactionValues(variable *models.EnvironmentVariable, resolved string) []string {
	legacy := envvars.LegacyEscaped(variable, resolved)
	values := []string{legacy, resolved}
	values = append(values, shellQuotedForms(resolved)...)
	values = append(values, shellQuotedForms(legacy)...)
	if variable.IsMultiline || variable.IsLiteral {
		unquoted := legacy
		if strings.HasPrefix(unquoted, "'") && strings.HasSuffix(unquoted, "'") && len(unquoted) >= 2 {
			unquoted = unquoted[1 : len(unquoted)-1]
		}
		values = append(values, logRedactionVariants(unquoted, variable.IsMultiline)...)
	}
	out := []string{}
	for _, value := range values {
		if value != "" && !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	return out
}

func logRedactionVariants(value string, splitLines bool) []string {
	values := []string{value, escapeBashEnvValue(value)}
	values = append(values, shellQuotedForms(value)...)
	values = append(values, strings.NewReplacer("\r\n", `\n`, "\r", `\n`, "\n", `\n`).Replace(value))
	if splitLines {
		values = append(values, lineBreak.Split(value, -1)...)
	}
	return values
}

func escapeBashEnvValue(value string) string {
	if value == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func shellQuotedForms(value string) []string {
	once := strings.ReplaceAll(value, "'", `'\''`)
	if once == value {
		return nil
	}
	return []string{once, strings.ReplaceAll(once, "'", `'\''`)}
}

func plainLogValue(key, value string) bool {
	if secretKey.MatchString(key) {
		return false
	}
	if strings.HasPrefix(key, "SERVICE_URL_") || strings.HasPrefix(key, "SERVICE_FQDN_") || plainNumber.MatchString(value) {
		return true
	}
	switch strings.ToLower(value) {
	case "production", "development", "localhost":
		return true
	}
	return false
}

func workloadRedactor(u *apiwrite.Unit, workload *models.NodeWorkload) (func(string) string, error) {
	known, locked, err := workloadSecrets(u, workload)
	if err != nil {
		return func(string) string { return remote.Redacted }, err
	}
	return func(text string) string { return remote.Redact(text, known, locked) }, nil
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}
