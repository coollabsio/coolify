package webhooks

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/gitevents"
	"app/internal/handoff"
	"app/internal/phpvalue"
)

// The clock difference that Stripe\Webhook accepts. An older delivery can be a replay.
const stripeTolerance = 300

var (
	errStripeSignature = errors.New("invalid_signature")
	errStripePayload   = errors.New("invalid_payload")
)

// Stripe is Webhook\Stripe::events().
var Stripe = handle(stripe, plain)

func stripe(d *delivery) (*apiwrite.Response, error) {
	refuse := func(reason, message string) (*apiwrite.Response, error) {
		if err := d.WebhookFailure("stripe", reason, apiwrite.M()); err != nil {
			return nil, err
		}
		return &apiwrite.Response{Status: http.StatusBadRequest, Body: apiwrite.HTML(message)}, nil
	}
	secret := config.Get().Billing.WebhookSecret
	if phpvalue.Trim(config.Get().Billing.APIKey) == "" || phpvalue.Trim(secret) == "" {
		return refuse("stripe_not_configured", "Invalid signature.")
	}
	// The SDK compares with time(), also when the tests fix the clock of Laravel.
	err := verifyStripe(d.body, d.headerText("Stripe-Signature"), secret, time.Now().Unix())
	if err == nil {
		event, failure := apiwrite.Decode(d.body)
		if failure == nil && phpvalue.IsArray(event) {
			d.Dispatch(handoff.Job{Class: `App\Jobs\StripeProcessJob`, Args: handoff.Args{"event": event}})
			return say("Webhook received. Cool cool cool cool cool.")
		}
		err = errStripePayload
	}
	if err == errStripeSignature {
		return refuse(err.Error(), "Invalid signature.")
	}
	return refuse(err.Error(), "Invalid webhook.")
}

// verifyStripe is Stripe\WebhookSignature::verifyHeader(). A part without "="
// makes PHP throw another exception, which counts as an invalid payload.
func verifyStripe(body []byte, header, secret string, now int64) error {
	timestamp, found := int64(-1), false
	signatures := []string{}
	for item := range strings.SplitSeq(header, ",") {
		key, value, ok := strings.Cut(item, "=")
		if !ok && (key == "t" && !found || phpvalue.Trim(key) == "v1") {
			return errStripePayload
		}
		if key == "t" && !found {
			if found = true; gitevents.IsNumeric(value) {
				timestamp = apiwrite.Int(value)
			}
		}
		if phpvalue.Trim(key) == "v1" {
			signatures = append(signatures, value)
		}
	}
	if timestamp == -1 {
		return errStripeSignature
	}
	expected, valid := sign(append([]byte(apiwrite.String(timestamp)+"."), body...), secret), false
	for _, signature := range signatures {
		valid = valid || equal(expected, signature)
	}
	if !valid || math.Abs(float64(now-timestamp)) > stripeTolerance {
		return errStripeSignature
	}
	return nil
}
