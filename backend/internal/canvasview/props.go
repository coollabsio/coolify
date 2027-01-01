package canvasview

import (
	"errors"
	"strconv"

	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webshell"
)

// Dataset are the data-* attributes of the canvas. Its API calls send the team, so they keep the team of the page.
func Dataset(c *webauth.Context, team int64, attributes ...any) inertia.Props {
	return inertia.P(attributes...).With("team", strconv.FormatInt(team, 10)).With("user", strconv.FormatInt(c.User.ID, 10))
}

// LinkIf is the relative URL of a route, or null when the user cannot use it.
func LinkIf(c *webauth.Context, allowed bool, route string, params ...string) any {
	if !allowed {
		return nil
	}
	return c.Path(route, params...)
}

// Failed renders the canvas again after a failed form: field errors, or a toast.
func Failed(c *webauth.Context, failure error, fields bool, path string, page func(errors inertia.Props) (*webauth.Response, error)) (*webauth.Response, error) {
	c.RenderAs(path)
	if fields {
		messages, err := FormErrors(c, failure)
		if err != nil {
			return nil, err
		}
		return page(messages)
	}
	text, err := webshell.ErrorText(c, failure)
	if err != nil {
		return nil, err
	}
	webshell.FlashToast(c, webshell.Toast("error", text))
	return page(nil)
}

func WithErrors(props, errors inertia.Props) inertia.Props {
	if errors == nil {
		return props
	}
	return props.With("errors", errors)
}

// FormErrors flashes the toast of a failed tag form, or returns its field errors.
func FormErrors(c *webauth.Context, err error) (inertia.Props, error) {
	var invalid *webauth.Invalid
	if errors.As(err, &invalid) {
		messages := inertia.Props{}
		for _, message := range invalid.Errors {
			if messages.Get(message.Field) == nil {
				messages = messages.With(message.Field, message.Message)
			}
		}
		return messages, nil
	}
	text, err := webshell.ErrorText(c, err)
	if err == nil {
		webshell.FlashToast(c, webshell.Toast("error", text))
	}
	return nil, err
}
