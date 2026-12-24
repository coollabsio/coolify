package composestore

import (
	"app/internal/apiwrite"
	"app/internal/compose/php"
)

// LogDrain is generate_log_drain_configuration() for the settings of a server with a log drain.
func LogDrain(settings *apiwrite.Record) *php.Array {
	return logDrain(settings, settings.Text("logdrain_type"))
}
