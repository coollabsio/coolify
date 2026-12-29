package composestore

import (
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"

	"go.laravel.com/crypt"
)

// LogDrain is generate_log_drain_configuration() for the settings of a server with a log drain.
func LogDrain(settings *models.ServerSetting, key *crypt.Encrypter) *php.Array {
	return logDrain(settings, key, phpvalue.OrEmpty(settings.LogdrainType))
}
