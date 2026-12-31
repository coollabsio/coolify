package nodetask

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/workload"
	"app/models"
)

const taskRedacted = "<REDACTED>"

type taskRedactor func(text string) string

var (
	taskReference   = regexp.MustCompile(`\{\{[\s\v]*(\w+)\.([^{}\s\v]+)[\s\v]*\}\}`)
	taskSecretKey   = regexp.MustCompile(`(?i)PASS|SECRET|TOKEN|KEY|AUTH|CRED|PRIVATE|SALT|SIGN|CERT|DSN|PIN|OTP|SESSION|COOKIE`)
	taskPlainNumber = regexp.MustCompile(`^[0-9][0-9.:]*\n?$`)
	taskLineBreak   = regexp.MustCompile(`\r\n|\r|\n`)
)

// taskNewRedactor is EnvironmentVariable::logRedactionSecretsFor() for a cluster workload.
func taskNewRedactor(ctx context.Context, d *live.Deps, workloadID *int64) taskRedactor {
	if workloadID == nil {
		return redaction.Secrets{}.Redact
	}
	secrets := sync.OnceValues(func() (redaction.Secrets, error) {
		known, locked, err := taskSecrets(ctx, d, *workloadID)
		return redaction.Secrets{Known: known, Locked: locked}, err
	})
	return func(text string) string {
		value, err := secrets()
		if err != nil {
			return taskRedacted
		}
		return value.Redact(text)
	}
}

func taskSecrets(ctx context.Context, d *live.Deps, workloadID int64) (known, locked []string, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil || found == nil {
			return err
		}
		owner, err := workload.Variables(u, found)
		if err != nil {
			return err
		}
		variables, err := owner.List(false)
		if err != nil || len(variables) == 0 {
			return err
		}
		shared, err := models.ListOwned[models.SharedEnvironmentVariable](u.Ctx, owner.Team, "id", "true")
		if err != nil {
			return err
		}
		shownOnce := map[[2]string]bool{}
		for _, variable := range shared {
			if variable.IsShownOnce {
				shownOnce[[2]string{variable.Type, variable.Key}] = true
			}
		}
		for _, variable := range variables {
			raw, err := envvars.Value(u, variable)
			if err != nil {
				return err
			}
			resolved, err := owner.Resolve(raw, nil, envvars.Everything)
			if err != nil {
				return err
			}
			if resolved == nil || *resolved == "" {
				continue
			}
			values := taskLogRedactionValues(variable, *resolved)
			rawValue := phpvalue.OrEmpty(raw)
			lockedForLogs := variable.IsShownOnce || variable.IsFileSecret || taskReferencesLocked(rawValue, shownOnce)
			if lockedForLogs {
				locked = append(locked, values...)
				continue
			}
			if !found.RedactAllEnvValuesInLogs {
				continue
			}
			for _, value := range values {
				if !taskPlainLogValue(variable.Key, value) {
					known = append(known, value)
				}
			}
		}
		return nil
	})
	return known, locked, err
}

func taskReferencesLocked(value string, shownOnce map[[2]string]bool) bool {
	for _, match := range taskReference.FindAllStringSubmatch(value, -1) {
		if shownOnce[[2]string{match[1], match[2]}] {
			return true
		}
	}
	return false
}

func taskLogRedactionValues(variable *models.EnvironmentVariable, resolved string) []string {
	legacy := envvars.LegacyEscaped(variable, resolved)
	values := []string{legacy, resolved}
	values = append(values, taskShellQuotedForms(resolved)...)
	values = append(values, taskShellQuotedForms(legacy)...)
	if variable.IsMultiline || variable.IsLiteral {
		unquoted := legacy
		if strings.HasPrefix(unquoted, "'") && strings.HasSuffix(unquoted, "'") && len(unquoted) >= 2 {
			unquoted = unquoted[1 : len(unquoted)-1]
		}
		values = append(values, taskLogRedactionVariants(unquoted, variable.IsMultiline)...)
	}
	out := []string{}
	for _, value := range values {
		if value != "" && !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	return out
}

func taskLogRedactionVariants(value string, splitLines bool) []string {
	values := []string{value, taskEscapeBashEnvValue(value)}
	values = append(values, taskShellQuotedForms(value)...)
	values = append(values, strings.NewReplacer("\r\n", `\n`, "\r", `\n`, "\n", `\n`).Replace(value))
	if splitLines {
		values = append(values, taskLineBreak.Split(value, -1)...)
	}
	return values
}

func taskEscapeBashEnvValue(value string) string {
	if value == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func taskShellQuotedForms(value string) []string {
	once := strings.ReplaceAll(value, "'", `'\''`)
	if once == value {
		return nil
	}
	return []string{once, strings.ReplaceAll(once, "'", `'\''`)}
}

func taskPlainLogValue(key, value string) bool {
	if taskSecretKey.MatchString(key) {
		return false
	}
	if strings.HasPrefix(key, "SERVICE_URL_") || strings.HasPrefix(key, "SERVICE_FQDN_") || taskPlainNumber.MatchString(value) {
		return true
	}
	switch strings.ToLower(value) {
	case "production", "development", "localhost":
		return true
	}
	return false
}
