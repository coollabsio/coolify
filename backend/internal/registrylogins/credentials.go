package registrylogins

import (
	"context"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
	"go.laravel.com/crypt"
)

// Refusal is a reason for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// Secret is a login for one command. Never store or log it.
type Secret struct{ Username, Password string }

// ForImage reads the login of a team credential for an image. It is nil when no credential is selected. Call it again for each
// deployment and build, because the credential can change.
func ForImage(ctx context.Context, key *crypt.Encrypter, team int64, credential *int64, image string) (*Secret, error) {
	if credential == nil {
		return nil, nil
	}
	found, err := models.FirstOwned[models.RegistryCredential](ctx, team, "", "id=$2", *credential)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, Refusal("The registry credential of this application is not available to its team anymore. Select another one in the General settings.")
	}
	if found.Registry != FromImage(image) {
		return nil, Refusal(fmt.Sprintf("The registry credential %s is for %s, not for the registry of %s.", found.Name, found.Registry, image))
	}
	password, err := found.Password.Open(key)
	if err != nil {
		return nil, err
	}
	return &Secret{found.Username, password}, nil
}

// SaveCredential creates the credential of a team, or changes it when it is not nil. An empty password keeps the old one.
// source is the start of the audit event: "ui" or "api".
func SaveCredential(u *apiwrite.Unit, source string, team int64, credential *models.RegistryCredential, in apiwrite.Input) (*models.RegistryCredential, *apiwrite.Errors, error) {
	password := "required"
	if credential != nil {
		password = "nullable"
	}
	errs := in.Validate(apiwrite.Messages{
		"registry.regex":     Hint,
		"username.not_regex": "The username cannot contain a colon or control characters.",
		"password.not_regex": "The password cannot contain control characters.",
	},
		apiwrite.F("name", "required", "string", "max:255"),
		apiwrite.F("registry", "required", "string", "max:255", "regex:/"+Pattern+"/"),
		apiwrite.F("username", "required", "string", "max:255", `not_regex:/[:\x00-\x1F\x7F]/`),
		apiwrite.F("password", password, "string", "max:8192", `not_regex:/[\x00-\x1F\x7F]/`),
	)
	if errs.Any() {
		return nil, errs, nil
	}
	values := apiwrite.M("name", phpvalue.Trim(in.Text("name")), "registry", in.Text("registry"), "username", in.Text("username"))
	if in.Text("password") != "" {
		values.Set("password", in.Text("password"))
	}
	action := "updated"
	var err error
	if credential == nil {
		action = "created"
		values.Set("team_id", team)
		credential, err = models.Create[models.RegistryCredential](u.Ctx, values)
	} else {
		err = models.Update(u.Ctx, credential, values)
	}
	if err != nil {
		return nil, errs, err
	}
	return credential, errs, auditCredential(u, source, action, credential)
}

// DeleteCredential refuses a credential that an application or a cluster uses.
func DeleteCredential(u *apiwrite.Unit, source string, credential *models.RegistryCredential) error {
	// The lock stops a request that selects the credential now.
	credential, err := models.Lock[models.RegistryCredential](u.Ctx, credential.ID)
	if err != nil || credential == nil {
		return err
	}
	workloads, err := models.CountOwned[models.NodeWorkload](u.Ctx, credential.TeamID, "registry_credential_id=$2", credential.ID)
	if err != nil {
		return err
	}
	if workloads > 0 {
		return Refusal("This credential is used by " + counted(workloads, "application") + ". Select another credential there first.")
	}
	clusters, err := models.CountOwned[models.NodeCluster](u.Ctx, credential.TeamID, "image_registry_credential_id=$2", credential.ID)
	if err != nil {
		return err
	}
	if clusters > 0 {
		return Refusal("This credential is the image storage login of " + counted(clusters, "cluster") + ". Select another credential there first.")
	}
	if err := models.Delete(u.Ctx, credential); err != nil {
		return err
	}
	return auditCredential(u, source, "deleted", credential)
}

func counted(count int, noun string) string {
	if count != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", count, noun)
}

func auditCredential(u *apiwrite.Unit, source, action string, credential *models.RegistryCredential) error {
	return u.Audit(source+".registry_credential."+action, apiwrite.M("team_id", credential.TeamID, "registry_credential_uuid", credential.UUID, "registry", credential.Registry))
}
