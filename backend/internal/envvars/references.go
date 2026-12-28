package envvars

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/phpvalue"
	"app/models"
)

type sharedReference struct{ kind, key string }

func references(text string) []sharedReference {
	var out []sharedReference
	for _, match := range reference.FindAllStringSubmatch(text, -1) {
		out = append(out, sharedReference{match[1], match[2]})
	}
	return out
}

// Policy tells what to do with a new reference to a shared variable when nobody can be asked.
type Policy int

const (
	// AllowWithoutUser is for changes that a user saves. A live job then has no user to check.
	AllowWithoutUser Policy = iota
	// DenyWithoutUser is for a Compose file that a deployment reads from the repository.
	DenyWithoutUser
	// DenyAlways is for a Compose file that is loaded without an action of the user.
	DenyAlways
)

// AuthorizeReferences is authorizeAddedSharedVariableReferencesIn(): the user of the request can add
// only references to shared variables whose value the user can read. The error is a
// *apiwrite.ValidationError for field.
func (o *Owner) AuthorizeReferences(stored, value, field string, policy Policy) error {
	user := o.unit.Principal()
	if policy == DenyAlways {
		user = nil
	}
	if user == nil && policy == AllowWithoutUser {
		return nil
	}
	before := references(stored)
	for _, ref := range references(value) {
		if !slices.Contains(sharedTypes, ref.kind) || slices.Contains(before, ref) {
			continue
		}
		name := ref.kind + "." + ref.key
		switch {
		case policy == DenyAlways:
			return &apiwrite.ValidationError{Field: field, Message: "It adds a reference to the shared variable " + name + ". Check the Docker Compose file, then load it with the Load compose button."}
		case user == nil:
			return &apiwrite.ValidationError{Field: field, Message: "It adds a reference to the shared variable " + name + ", and no user is logged in to check that the reference is allowed. Load the Docker Compose file in Coolify as a user who can read the variable, then deploy again."}
		case o.canRead(user, ref.kind):
			continue
		// An admin can read each team and server variable, so only the scope of the token is in the way.
		case (ref.kind == "team" || ref.kind == "server") && user.Admin && user.TeamID == o.Team:
			return &apiwrite.ValidationError{Field: field, Message: "This API token is limited to selected projects, environments, or resources, so it cannot reference the " + ref.kind + " shared variable " + name + ". Use a token for the whole team."}
		default:
			return &apiwrite.ValidationError{Field: field, Message: "You cannot reference the shared variable " + name + ", because you cannot read its value."}
		}
	}
	return nil
}

// AuthorizeComposeReferences is authorizeAddedSharedVariableReferencesInCompose(). It also finds the
// references that YAML escapes hide.
func (o *Owner) AuthorizeComposeReferences(stored, source string, policy Policy) error {
	before, err := referenceText(stored)
	if err != nil {
		return err
	}
	after, err := referenceText(source)
	if err != nil {
		return err
	}
	return o.AuthorizeReferences(before, after, "docker_compose_raw", policy)
}

func referenceText(source string) (string, error) {
	text, err := compose.ReferenceText(source)
	if err != nil {
		return "", &apiwrite.ValidationError{Field: "docker_compose_raw", Message: err.Error()}
	}
	return text, nil
}

// AuthorizeMove is authorizeSharedVariableReferencesInEnvironment(): the stored references must stay
// readable for the user in the environment that the resource moves or is cloned to.
func (o *Owner) AuthorizeMove(project int64, environmentUUID, projectUUID string) error {
	user := o.unit.Principal()
	if user == nil {
		return nil
	}
	target := *o
	target.ProjectUUID, target.EnvironmentUUID = projectUUID, environmentUUID
	var denied []string
	if !target.canRead(user, "environment") {
		denied = append(denied, "environment")
	}
	if project != o.Project && !target.canRead(user, "project") {
		denied = append(denied, "project")
	}
	if len(denied) == 0 {
		return nil
	}
	rows, err := models.List[models.EnvironmentVariable](o.unit.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2", o.Model.Class, o.ID())
	if err != nil {
		return err
	}
	var refs []sharedReference
	for _, row := range rows {
		value, err := Value(o.unit, row)
		if err != nil {
			return err
		}
		refs = append(refs, references(phpvalue.OrEmpty(value))...)
	}
	if o.isApplication() || o.isService() {
		text, err := referenceText(o.Text("docker_compose_raw"))
		if err != nil {
			return err
		}
		refs = append(refs, references(text)...)
	}
	for _, ref := range refs {
		if slices.Contains(denied, ref.kind) {
			return &apiwrite.ValidationError{Field: "environment_uuid", Message: "The resource references the shared variable " + ref.kind + "." + ref.key + ", and you cannot read the " + ref.kind + " variables of the target environment."}
		}
	}
	return nil
}
