package apivulnerabilities

import (
	"database/sql"
	"net/http"
	"slices"
	"strings"

	"app/internal/access"
	"app/internal/phpvalue"
)

// Marker is the security marker of a resource in a list, from the stored security status.
type Marker struct {
	Status  string  `json:"status"`
	Text    string  `json:"text"`
	Label   string  `json:"label"`
	Tooltip *string `json:"tooltip"`
}

var markerTexts = map[string]string{"update_now": "Update now", "no_fix": "No fix yet"}

// Markers is VulnerabilityMarkers::for() by UUID. It covers the resources of the team, or those of one environment.
// The caller hides the resources that the user cannot see.
func Markers(r *http.Request, db *sql.DB, team int64, environment string) (map[string]Marker, error) {
	l, err := Handler{DB: db}.begin(r, access.Principal{TeamID: team})
	if err != nil {
		return nil, err
	}
	defer l.tx.Rollback()
	all, err := l.resources("", "")
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(r *resource) bool { return environment != "" && r.environment != environment })
	if err := l.owners(all, false); err != nil {
		return nil, err
	}
	out := map[string]Marker{}
	for _, r := range all {
		status, _, _, err := l.stored(r)
		if err != nil {
			return nil, err
		}
		if text := markerTexts[status.status]; text != "" {
			marker := Marker{Status: status.status, Text: text, Label: "Security: " + strings.ToLower(text)}
			if status.status == "update_now" && len(status.entries) > 0 && phpvalue.Filled(status.entries[0].Sentence) {
				marker.Tooltip = &status.entries[0].Sentence
				marker.Label += ". " + *marker.Tooltip
			}
			out[r.uuid] = marker
		}
	}
	return out, nil
}
