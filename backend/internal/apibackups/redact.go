package apibackups

import "regexp"

// Only pass simple status text and masked assignments through the pilot.
// Suppress ambiguous output until the full PHP log redactor is available.
var (
	assignment       = regexp.MustCompile(`(?i)\b([a-z0-9_-]+\s*=\s*)[^\s,;"']+`)
	simpleMessage    = regexp.MustCompile(`^[a-zA-Z0-9 .,!?()/\n\t_-]*$`)
	sensitivePattern = regexp.MustCompile(`(?i)\b(bearer\s+|gh[pousr]_|gl(pat|cbt|rt)-|A(KIA|BIA|CCA|SIA)[A-Z0-9]{16}|private key)`)
)

func maskVolumeMessage(text string) string {
	if sensitivePattern.MatchString(text) || !simpleMessage.MatchString(assignment.ReplaceAllString(text, "")) {
		return "[LOG SUPPRESSED: REDACTION FAILED]"
	}
	return assignment.ReplaceAllString(text, "${1}<REDACTED>")
}
