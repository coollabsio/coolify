// Package webcredentials creates private keys and cloud provider tokens for the pages of the Svelte interface. It ports
// App\Actions\PrivateKey and App\Actions\CloudProviderToken. The caller checks the create policy.
package webcredentials

import (
	"crypto/sha1"
	"fmt"
	"slices"

	"app/internal/apikeys"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// Refusal is an exception of PHP with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

const generateLimit = 10

// GenerateKey is PrivateKey::generateNewKeyPair() and createAndStore(). Its record is the new key.
func GenerateKey(c *webauth.Context, kind string, team int64) (key *apiwrite.Record, err error) {
	if !slices.Contains(apikeys.GeneratedTypes, kind) {
		return nil, Refusal("Invalid private key type.")
	}
	name, private, err := newPair(c, kind)
	if err != nil {
		return nil, err
	}
	return store(c, apiwrite.M("name", name, "description", "Created by Coolify", "private_key", private, "team_id", team))
}

// newPair is PrivateKey::generateNewKeyPair() for a known kind.
func newPair(c *webauth.Context, kind string) (name, private string, err error) {
	refused := func(text string) error { return Refusal("Failed to generate new " + kind + " key: " + text) }
	ip := c.ClientIP()
	limiter := fmt.Sprintf("livewire-rate-limiter:%x", sha1.Sum([]byte(`App\Models\PrivateKey|generateNewKeyPair|`+ip)))
	allowed, wait, err := c.Limit(limiter, generateLimit, 60)
	if err != nil {
		return "", "", err
	}
	if !allowed {
		return "", "", refused(fmt.Sprintf(`Too many requests from [%s] to method [generateNewKeyPair] on component: [App\Models\PrivateKey]. Retry in %d seconds.`, ip, wait))
	}
	name, err = apiwrite.RandomName()
	if err != nil {
		return "", "", err
	}
	private, err = apikeys.Generate(c, kind)
	if err != nil {
		return "", "", refused(err.Error())
	}
	return name, private, nil
}

func store(c *webauth.Context, attributes *apiwrite.Map) (key *apiwrite.Record, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		key, err = u.Create("private_key", attributes)
		return err
	})
	return key, err
}

// KeyInput has the fields of the form for a pasted key.
func KeyInput(c *webauth.Context) apiwrite.Input {
	in := c.Form()
	return apiwrite.Input{Map: apiwrite.M("name", in.Get("name"), "description", in.Get("description"), "value", in.Get("value"))}
}

// CheckKey validates the fields of KeyInput.
func CheckKey(in apiwrite.Input) *apiwrite.Errors {
	messages := apiwrite.MessagesOf("combinedMessages()")
	messages["value.required"] = "The Private Key field is required."
	messages["value.string"] = "The Private Key must be a valid string."
	return in.Validate(messages, apiwrite.F("name", apiwrite.RulesOf("nameRules()")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("value", "required|string"))
}

// CreateKey is CreatePrivateKey::handle() after CheckKey.
func CreateKey(c *webauth.Context, in apiwrite.Input, team int64) (*apiwrite.Record, error) {
	return store(c, apiwrite.M("name", in.Get("name"), "description", in.Get("description"), "private_key", phpvalue.Trim(in.Text("value"))+"\n", "team_id", team))
}

// InspectKey is CreatePrivateKey::inspect().
func InspectKey(value any) inertia.Props {
	private, _ := value.(string)
	if problem := apikeys.ValidationError(private); problem != "" {
		return inertia.P("publicKey", "", "error", problem)
	}
	return inertia.P("publicKey", apikeys.PublicKey(private), "error", nil)
}

// PublicKey is $privateKey->public_key.
func PublicKey(key *apiwrite.Record) string { return apikeys.PublicKey(key.Text("private_key")) }
