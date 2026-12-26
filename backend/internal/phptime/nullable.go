package phptime

import (
	"database/sql"
	"time"
)

func AgoOrNil(t sql.NullTime, now time.Time) any {
	if !t.Valid {
		return nil
	}
	return Ago(t.Time, now)
}
