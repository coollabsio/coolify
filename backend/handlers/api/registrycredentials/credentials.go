// Package registrycredentials has the registry logins of a team, which only a team admin can use.
package registrycredentials

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/registrylogins"
	"app/models"
)

var fields = []string{"name", "registry", "username", "password"}

// view never has the password.
func view(credential *models.RegistryCredential) *apiwrite.Map {
	return apiwrite.M("uuid", credential.UUID, "name", credential.Name, "registry", credential.Registry, "username", credential.Username)
}

func Index(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	credentials, err := models.ListOwned[models.RegistryCredential](c.Ctx, c.P.TeamID, "name, id", "true")
	if err != nil {
		return nil, err
	}
	list := make([]*apiwrite.Map, len(credentials))
	for i, credential := range credentials {
		list[i] = view(credential)
	}
	return apiwrite.JSON(200, list)
}

func Show(c *apiwrite.Call) (*apiwrite.Response, error) {
	credential, err := find(c)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, view(credential))
}

func Create(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	return save(c, 201, nil)
}

func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	credential, err := find(c)
	if err != nil {
		return nil, err
	}
	return save(c, 200, credential)
}

func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	credential, err := find(c)
	if err != nil {
		return nil, err
	}
	err = registrylogins.DeleteCredential(c.Unit, "api", credential)
	if refused, ok := errors.AsType[registrylogins.Refusal](err); ok {
		return nil, apiwrite.FailMessage(409, refused.Error())
	}
	if err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Registry credential deleted.")
}

func find(c *apiwrite.Call) (*models.RegistryCredential, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	credential, err := models.LoadOwned[models.RegistryCredential](c.Ctx, c.P.TeamID, "uuid=$2", c.Param("uuid"))
	if err == nil && credential == nil {
		err = apiwrite.NotFound("Registry credential")
	}
	return credential, err
}

// save keeps the fields that an update does not send.
func save(c *apiwrite.Call, status int, credential *models.RegistryCredential) (*apiwrite.Response, error) {
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	// A setting that this route does not know is an error with its name.
	if errs := in.Validate(apiwrite.APIMessages(nil)).Extra(in, fields...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if credential != nil {
		for name, value := range map[string]string{"name": credential.Name, "registry": credential.Registry, "username": credential.Username} {
			if !in.Has(name) {
				in.Set(name, value)
			}
		}
	}
	if registry, ok := in.Get("registry").(string); ok {
		in.Set("registry", registrylogins.Normalize(registry))
	}
	saved, errs, err := registrylogins.SaveCredential(c.Unit, "api", c.P.TeamID, credential, in)
	if err != nil {
		return nil, err
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	return apiwrite.JSON(status, view(saved))
}
