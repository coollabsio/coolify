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

// ISOOrNil is ISO, and nil for no time.
func ISOOrNil(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return ISO(t.Time)
}
