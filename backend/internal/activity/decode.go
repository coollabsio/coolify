package activity

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
)

// Failure is RunRemoteProcess::failureWithoutExitCode(): the message of a task that timed out or lost its worker, or nil.
func Failure(properties *apiwrite.Map) any {
	if properties.Get("exitCode") != nil || properties.Get("status") != Failed {
		return nil
	}
	if message := apiwrite.String(properties.Get("error")); message != "" {
		return message
	}
	return "The task failed."
}

// OutputOf reads the log and the end of an activity that belongs to a resource. output is nil without that activity.
func OutputOf(u *apiwrite.Unit, id string, subject *apiwrite.Record) (output *string, exitCode, failure any, err error) {
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil, nil, nil, nil
	}
	var log string
	var raw []byte
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE(description,''),COALESCE(properties,'{}') FROM activity_log WHERE id=$1 AND subject_type=$2 AND subject_id=$3`,
		number, subject.Model.Class, subject.ID()).Scan(&log, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	decoded, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, nil, nil, err
	}
	if properties, ok := decoded.(*apiwrite.Map); ok {
		exitCode, failure = properties.Get("exitCode"), Failure(properties)
	}
	text := Output(log)
	return &text, exitCode, failure, nil
}

// Output is RunRemoteProcess::decodeOutput().
func Output(log string) string {
	var lines []struct {
		Order  json.Number
		Output string
	}
	if json.Unmarshal([]byte(log), &lines) != nil {
		return ""
	}
	order := func(n json.Number) float64 {
		f, _ := n.Float64()
		return f
	}
	slices.SortStableFunc(lines, func(a, b struct {
		Order  json.Number
		Output string
	}) int {
		return cmp.Compare(order(a.Order), order(b.Order))
	})
	var out strings.Builder
	for _, line := range lines {
		out.WriteString(line.Output)
	}
	return out.String()
}
