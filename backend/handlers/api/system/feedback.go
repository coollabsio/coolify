package system

import (
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
)

// Feedback is OtherController::feedback(). webhook is
// config('constants.webhooks.feedback_discord_webhook').
func Feedback(webhook string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		if errs := in.Validate(nil, apiwrite.F("content", "required|string|min:10|max:2000")); errs.Any() {
			return nil, apiwrite.Fail(422, apiwrite.M("message", errs.Summary(), "errors", errs))
		}
		if webhook != "" {
			if err := c.Commit(); err != nil {
				return nil, err
			}
			response, err := c.HTTP.Do(c.Ctx, outbound.Request{
				Method: "POST", URL: webhook, Timeout: 5 * time.Second,
				JSON: apiwrite.M("content", in.Get("content"), "allowed_mentions", apiwrite.M("parse", []any{})),
			})
			var connection *outbound.ConnectionError
			if err != nil && !errors.As(err, &connection) {
				return nil, err
			}
			if err != nil || !response.Successful() {
				return nil, apiwrite.FailMessage(502, "Feedback could not be delivered.")
			}
		}
		return apiwrite.Message(200, "Feedback sent.")
	}
}
