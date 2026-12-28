package servertransfer

import (
	"slices"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/models"
)

const (
	// maxLogEntries is the number of log lines that the UI shows.
	maxLogEntries = 100
	// maxStoredBytes is the largest transfer state, as JSON, in the server row.
	maxStoredBytes = 65536
	// staleAfter is longer than the transfer job can run. An older running state
	// is left over from a stopped worker.
	staleAfter = 1800 * time.Second
)

func entry(u *apiwrite.Unit, level, message string) *apiwrite.Map {
	return apiwrite.M("at", u.Now().Format(isoTime), "level", level, "message", message)
}

func isRunning(u *apiwrite.Unit, server *models.Server) bool {
	migration := section(Metadata(server), "migration")
	text, _ := migration.Get("started_at").(string)
	started, err := time.Parse(isoTime, text)
	return migration.Get("status") == "running" && err == nil && started.After(u.Now().Add(-staleAfter))
}

func writeMigration(u *apiwrite.Unit, server *models.Server, migration *apiwrite.Map) error {
	limited, err := limitStoredSize(migration)
	if err != nil {
		return err
	}
	metadata := Metadata(server)
	metadata.Set("migration", limited)
	return saveMetadata(u, server, metadata)
}

// limitStoredSize cuts the texts and lists, and then drops the oldest log lines,
// until the state fits maxStoredBytes. The target instance chooses many of the
// texts, and every scheduler run loads the server rows of all teams.
func limitStoredSize(migration *apiwrite.Map) (*apiwrite.Map, error) {
	var limited *apiwrite.Map
	for _, limit := range [][2]int{{1000, maxLogEntries}, {200, 50}, {50, 20}} {
		limited = cut(migration, limit[0], limit[1]).(*apiwrite.Map)
		for {
			raw, err := apiwrite.Encode(limited)
			if err != nil {
				return nil, err
			}
			if len(raw) <= maxStoredBytes {
				return limited, nil
			}
			log, _ := limited.Get("log").([]any)
			if len(log) <= 1 {
				break
			}
			limited.Set("log", log[1:])
		}
	}
	return limited, nil
}

func cut(value any, text, items int) any {
	switch v := value.(type) {
	case string:
		if utf8.RuneCountInString(v) > text {
			return string([]rune(v)[:text]) + "..."
		}
	case []any:
		out := slices.Clone(v[max(0, len(v)-items):])
		for i := range out {
			out[i] = cut(out[i], text, items)
		}
		return out
	case *apiwrite.Map:
		out := apiwrite.M()
		for _, key := range v.Keys() {
			out.Set(key, cut(v.Get(key), text, items))
		}
		return out
	}
	return value
}
