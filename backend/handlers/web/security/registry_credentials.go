package security

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/registrylogins"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// registryAccess is open to team admins of an instance with clusters.
func registryAccess(c *webauth.Context) error {
	enabled, err := clusternode.Enabled(c)
	switch {
	case err != nil:
		return err
	case !enabled:
		return webauth.NotFound
	case !c.Team.Admin():
		return webauth.Forbidden
	}
	return nil
}

func RegistryCredentials(c *webauth.Context) (*webauth.Response, error) {
	if err := registryAccess(c); err != nil {
		return nil, err
	}
	credentials, err := models.ListOwned[models.RegistryCredential](c, c.Team.ID, "name, id", "true")
	if err != nil {
		return nil, err
	}
	list := make([]inertia.Props, len(credentials))
	for i, credential := range credentials {
		used, err := models.CountOwned[models.NodeWorkload](c, c.Team.ID, "registry_credential_id=$2", credential.ID)
		if err != nil {
			return nil, err
		}
		list[i] = inertia.P("uuid", credential.UUID, "name", credential.Name, "registry", credential.Registry, "username", credential.Username, "workloadsCount", used,
			"updateUrl", c.Path("security.registry-credentials.update", "registry_credential_uuid", credential.UUID),
			"deleteUrl", c.Path("security.registry-credentials.destroy", "registry_credential_uuid", credential.UUID))
	}
	return render(c, "Security/RegistryCredentials", "Registry Credentials", inertia.P("credentials", list,
		"defaultRegistry", registrylogins.DockerHub, "storeUrl", c.Path("security.registry-credentials.store")), nil)
}

func StoreRegistryCredential(c *webauth.Context) (*webauth.Response, error) {
	return saveRegistryCredential(c, "")
}

func UpdateRegistryCredential(c *webauth.Context) (*webauth.Response, error) {
	return saveRegistryCredential(c, c.Params["registry_credential_uuid"])
}

// saveRegistryCredential returns the normalized registry, which the form shows after each save.
func saveRegistryCredential(c *webauth.Context, uuid string) (*webauth.Response, error) {
	if err := registryAccess(c); err != nil {
		return nil, err
	}
	in := c.Form().Only("name", "registry", "username", "password")
	registry := registrylogins.Normalize(in.Text("registry"))
	in.Set("registry", registry)
	var errs *apiwrite.Errors
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		var credential *models.RegistryCredential
		if uuid != "" {
			if credential, err = find[models.RegistryCredential](c, u, uuid, ""); err != nil {
				return err
			}
		}
		_, errs, err = registrylogins.SaveCredential(u, "ui", c.Team.ID, credential, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	if errs.Any() {
		return c.JSON(422, inertia.P("errors", webaction.FirstMessages(errs), "registry", registry))
	}
	return c.JSON(200, inertia.P("registry", registry, "toasts", []inertia.Props{webshell.Toast("success", "Registry credential saved.")}))
}

func DeleteRegistryCredential(c *webauth.Context) (*webauth.Response, error) {
	if err := registryAccess(c); err != nil {
		return nil, err
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		credential, err := find[models.RegistryCredential](c, u, c.Params["registry_credential_uuid"], "")
		if err != nil {
			return err
		}
		return registrylogins.DeleteCredential(u, "ui", credential)
	})
	if refused, ok := errors.AsType[registrylogins.Refusal](err); ok {
		return c.JSON(200, inertia.P("toast", webshell.Toast("error", refused.Error())))
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("toast", webshell.Toast("success", "Registry credential deleted.")))
}
