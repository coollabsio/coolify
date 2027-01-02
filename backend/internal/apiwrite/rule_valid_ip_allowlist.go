package apiwrite

import (
	"slices"
	"strings"

	"app/internal/compose"
)

// IPAllowlist is App\Rules\ValidIpAllowlist.
func IPAllowlist(_ *Validation, _ string, value any) []string {
	text, ok := value.(string)
	if !ok {
		return []string{"The :attribute must be a list of IP addresses or CIDR ranges."}
	}
	invalid := slices.DeleteFunc(compose.AllowlistEntries(text), compose.ValidAllowlistEntry)
	if len(invalid) == 0 {
		return nil
	}
	return []string{"The following entries are not valid IP addresses or CIDR ranges: " + strings.Join(invalid, ", ")}
}
