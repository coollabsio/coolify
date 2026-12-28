// Package stripe calls the Stripe API with the errors and retries of stripe-php,
// because the jobs send the text of an error to the root team.
package stripe

import (
	"cmp"
	"context"
	crypto "crypto/rand"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/outbound"
)

const (
	base    = "https://api.stripe.com/v1/"
	version = "2025-02-24.acacia" // Stripe\Util\ApiVersion::CURRENT

	pageSize  = "100"
	pagePause = 50 * time.Millisecond // Keeps a long list below the rate limit.
)

// Client uses STRIPE_API_KEY.
type Client struct {
	HTTP *outbound.Client
	// Retries is Stripe::setMaxNetworkRetries().
	Retries int
	// Key makes a repeated POST request harmless. A client with retries gets a random one for each request.
	Key string
}

// Error is an ApiErrorException.
type Error struct {
	Message, Code string
	Status        int
}

func (e *Error) Error() string { return e.Message }

// Missing reports an object that Stripe does not have.
func Missing(err error) bool {
	var failed *Error
	return errors.As(err, &failed) && failed.Code == "resource_missing" && (failed.Status == http.StatusNotFound || failed.Status == http.StatusBadRequest)
}

// Invalid is an InvalidRequestException: Stripe refuses the values of the request, and its text says why.
func Invalid(err error) bool {
	var failed *Error
	return errors.As(err, &failed) && (failed.Status == http.StatusNotFound || failed.Status == http.StatusBadRequest) && failed.Code != "rate_limit"
}

// Field is data_get() of an object, for example "items.data.0.price.id".
func Field(value any, path string) any {
	for name := range strings.SplitSeq(path, ".") {
		if list, ok := value.([]any); ok {
			i, err := strconv.Atoi(name)
			if err != nil || i < 0 || i >= len(list) {
				return nil
			}
			value = list[i]
			continue
		}
		object, _ := value.(*apiwrite.Map)
		value = object.Get(name)
	}
	return value
}

// Path adds an object ID to the name of a collection.
func Path(collection, id string) (string, error) {
	if strings.Trim(id, " \t\n\r\x00\v") == "" {
		return "", errors.New("The resource ID cannot be null or whitespace.")
	}
	return collection + "/" + url.QueryEscape(id), nil
}

// Get reads one object.
func (c Client) Get(ctx context.Context, collection, id string) (*apiwrite.Map, error) {
	return c.object(ctx, http.MethodGet, collection, id, nil)
}

// Delete ends one object, for example a subscription.
func (c Client) Delete(ctx context.Context, collection, id string) (*apiwrite.Map, error) {
	return c.object(ctx, http.MethodDelete, collection, id, nil)
}

// Update changes one object.
func (c Client) Update(ctx context.Context, collection, id string, fields url.Values) (*apiwrite.Map, error) {
	return c.object(ctx, http.MethodPost, collection, id, fields)
}

func (c Client) object(ctx context.Context, method, collection, id string, fields url.Values) (*apiwrite.Map, error) {
	path, err := Path(collection, id)
	if err != nil {
		return nil, err
	}
	return c.Do(ctx, method, path, fields)
}

// All reads every page of a list.
func (c Client) All(ctx context.Context, collection string, filter url.Values) ([]*apiwrite.Map, error) {
	filter.Set("limit", pageSize)
	var all []*apiwrite.Map
	for {
		page, err := c.Do(ctx, http.MethodGet, collection, filter)
		if err != nil {
			return nil, err
		}
		list := Data(page)
		all = append(all, list...)
		if len(list) == 0 || page.Get("has_more") != true {
			break
		}
		filter.Set("starting_after", apiwrite.String(list[len(list)-1].Get("id")))
	}
	return all, sleep(ctx, pagePause)
}

// Data has the objects of one page.
func Data(page *apiwrite.Map) (list []*apiwrite.Map) {
	values, _ := page.Get("data").([]any)
	for _, value := range values {
		if object, _ := value.(*apiwrite.Map); object != nil {
			list = append(list, object)
		}
	}
	return list
}

// Do sends one request. fields are the query of a GET request, else the form.
func (c Client) Do(ctx context.Context, method, path string, fields url.Values) (*apiwrite.Map, error) {
	key := config.Get().Billing.APIKey
	if key == "" {
		return nil, errors.New("No API key provided. Set your API key when constructing the StripeClient instance.")
	}
	req := outbound.Request{
		Method: method, URL: base + path, Token: key, Header: map[string]string{"Stripe-Version": version, "User-Agent": "Coolify"},
		Timeout: 80 * time.Second, ConnectTimeout: 30 * time.Second,
	}
	if method == http.MethodGet {
		if len(fields) > 0 {
			req.Query = fields
		}
	} else if req.Form = fields; fields == nil {
		req.Form = url.Values{}
	}
	if method == http.MethodPost && (c.Key != "" || c.Retries > 0) {
		req.Header["Idempotency-Key"] = cmp.Or(c.Key, crypto.Text())
	}
	for try := 0; ; try++ {
		response, err := c.HTTP.Do(ctx, req)
		if try < c.Retries && retries(response, err) {
			if err := sleep(ctx, pause(try+1, response)); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			text := "Could not connect to Stripe (" + base + path + ").  Please check your internet connection and try again.  If this problem persists, " +
				"you should check Stripe's service status at https://twitter.com/stripestatus, or let us know at support@stripe.com.\n\n(Network error: " + err.Error() + ")"
			if try > 0 {
				text += fmt.Sprintf("\n\nRequest was retried %d times.", try)
			}
			return nil, errors.New(text)
		}
		return parse(response)
	}
}

func parse(response *outbound.Response) (*apiwrite.Map, error) {
	value, err := apiwrite.Decode(response.Body)
	object, _ := value.(*apiwrite.Map)
	if err != nil {
		return nil, fmt.Errorf("Invalid response body from API: %s (HTTP response code was %d, json_last_error() was 4)", response.Body, response.Status)
	}
	if response.Successful() {
		if object == nil {
			return nil, errors.New("Stripe sent no object")
		}
		return object, nil
	}
	detail, _ := object.Get("error").(*apiwrite.Map)
	if detail == nil {
		return nil, fmt.Errorf("Invalid response object from API: %s (HTTP response code was %d)", response.Body, response.Status)
	}
	return nil, &Error{Message: apiwrite.String(detail.Get("message")), Code: apiwrite.String(detail.Get("code")), Status: response.Status}
}

// retries is CurlClient::shouldRetry().
func retries(response *outbound.Response, err error) bool {
	if err != nil {
		var failed *outbound.ConnectionError
		return errors.As(err, &failed)
	}
	switch response.Header.Get("Stripe-Should-Retry") {
	case "false":
		return false
	case "true":
		return true
	}
	return response.Status == http.StatusConflict || response.Status >= 500
}

// pause is CurlClient::sleepTime(): 0.5 to 2 seconds, or up to 60 seconds when Stripe asks for it.
func pause(try int, response *outbound.Response) time.Duration {
	const first, longest = 0.5, 2.0
	seconds := max(first, min(first*float64(int(1)<<(try-1)), longest)*0.5*(1+rand.Float64()))
	if response != nil {
		if after, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && after <= 60 {
			seconds = max(seconds, float64(after))
		}
	}
	return time.Duration(seconds * float64(time.Second))
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
