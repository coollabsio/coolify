package services

import (
	"encoding/base64"
	"errors"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/services"
)

func rejected(message string) error { return apiwrite.InvalidField("docker_compose_raw", message) }

// decodeCompose reads the base64 field and rejects a file that could inject commands.
func decodeCompose(value any) (string, error) {
	const notEncoded = "The docker_compose_raw should be base64 encoded."
	text, ok := value.(string)
	if !ok {
		return "", rejected(notEncoded)
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil || base64.StdEncoding.EncodeToString(raw) != text || !utf8.Valid(raw) {
		return "", rejected(notEncoded)
	}
	return string(raw), validate(string(raw))
}

func validate(source string) error {
	err := compose.Validate(source)
	var refused *compose.Error
	if errors.As(err, &refused) {
		return rejected(refused.Error())
	}
	return err
}

// rejection rolls the rows back and gives the 422 for a composeRejected. PHP
// clears the search cache before the rollback.
func rejection(c *apiwrite.Call, err error) (*apiwrite.Response, error) {
	var refused *services.ComposeRejected
	if !errors.As(err, &refused) {
		return nil, err
	}
	if err := c.Restart(); err != nil {
		return nil, err
	}
	c.ClearSearchCache(c.P.TeamID)
	errs := apiwrite.NewErrors()
	errs.Add("docker_compose_raw", refused.Message)
	return apiwrite.JSON(422, apiwrite.M("message", "Validation failed.", "errors", errs))
}
