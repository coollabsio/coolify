package tasks

import (
	"testing"

	"app/handlers/web/resources"
	"app/internal/webauth"
	"app/models"
)

func TestUpdateTimeout(t *testing.T) {
	for _, tc := range []struct {
		saved, input int64
		valid        bool
	}{{10, 10, true}, {10, 9, false}, {10, 30, true}, {300, 59, false}, {300, 60, true}, {300, 36001, false}} {
		// Leave the name empty so validation returns all errors without saving the task.
		page := &resources.Page{Context: &webauth.Context{Input: map[string]any{"timeout": tc.input, "command": "date", "frequency": "hourly"}}}
		_, err := Update(page, &models.ScheduledTask{Timeout: tc.saved})
		invalid, ok := err.(*webauth.Invalid)
		if !ok {
			t.Fatal(err)
		}
		valid := true
		for _, field := range invalid.Errors {
			if field.Field == "timeout" {
				valid = false
			}
		}
		if valid != tc.valid {
			t.Errorf("%d to %d: %v", tc.saved, tc.input, invalid.Errors)
		}
	}
}
