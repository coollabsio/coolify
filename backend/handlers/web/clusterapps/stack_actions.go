package clusterapps

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/gitclone"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// actingStack is a stack that the user may change, for an action that runs outside of the transaction that loaded it.
type actingStack struct {
	*apiwrite.Service
	id   int64
	user nodestack.User
}

func (p *stackPage) acting() actingStack {
	return actingStack{(&apiwrite.Call{Unit: p.unit}).Acting(), p.stack.ID,
		nodestack.User{ID: &p.User.ID, Actor: p.access, Sees: resourcepage.ConflictViewer{Context: p.Context}.Sees}}
}

// stackSaved is the answer of a form. values are the stored values of the form, and an empty message shows no toast.
func stackSaved(c *webauth.Context, message string, values any, err error) (*webauth.Response, error) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return resources.Toasts(c, inertia.P("failed", true), resourcepage.Failure(phpvalue.EscapeHTML(refusal.Message)))
	}
	if err != nil {
		return nil, webauth.Translated(err)
	}
	data := inertia.P("values", values)
	if message == "" {
		return resources.Toasts(c, data)
	}
	return resources.Toasts(c, data, resourcepage.Success(message))
}

// SaveStackName renames the stack.
var SaveStackName = openedStack(func(p *stackPage) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("name", "required|string|min:1|max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	name := strings.TrimSpace(in.Text("name"))
	if name == p.stack.Name {
		return stackSaved(p.Context, "", nil, nil)
	}
	return stackSaved(p.Context, "Stack saved.", nil, models.Update(p.unit.Ctx, p.stack, apiwrite.M("name", name)))
})

// SaveStackCompose stores a new Compose file. It asks the registry for the images, so it runs outside of a transaction.
func SaveStackCompose(c *webauth.Context) (*webauth.Response, error) {
	texts, err := rawTexts(c, "composeRaw")
	if err != nil {
		return nil, err
	}
	source := texts["composeRaw"]
	var acting actingStack
	if _, err := openedStack(func(p *stackPage) (*webauth.Response, error) {
		for _, level := range []string{clusternode.Write, clusternode.ReadSensitive} {
			if err := p.need(level); err != nil {
				return nil, err
			}
		}
		in := apiwrite.Input{Map: apiwrite.M("composeRaw", source)}
		if errs := in.Validate(nil, apiwrite.F("composeRaw", "required|string|max:262144")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		acting = p.acting()
		return nil, nil
	})(c); err != nil {
		return nil, err
	}
	changes, err := nodestack.Edit(c, acting.Service, acting.id, source, acting.user)
	message := "Compose file saved. Deploy the stack to apply it."
	if changes == nil {
		message = "The Compose file did not change."
	}
	return stackSaved(c, message, inertia.P("composeRaw", source), mappedErrors(err, nil, "composeRaw"))
}

// SaveStackGitOptions saves how the builds read the repository.
var SaveStackGitOptions = openedStack(func(p *stackPage) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	if !p.hasGit() {
		return nil, webauth.NotFound
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("isGitSubmodulesEnabled", "required|boolean"), apiwrite.F("isGitLfsEnabled", "required|boolean"),
		apiwrite.F("isGitShallowCloneEnabled", "required|boolean"), apiwrite.F("gitSshKnownHosts", "nullable|string|max:65535")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	saveHostKeys := in.Has("gitSshKnownHosts")
	keys := strings.TrimSpace(in.Text("gitSshKnownHosts"))
	if saveHostKeys {
		errs := apiwrite.NewErrors()
		nodebuild.CheckHostKeys(errs, keys)
		if errs.Any() {
			return nil, webauth.Fail("gitSshKnownHosts", errs.First())
		}
		if in.Has("loadedGitSshKnownHosts") && slices.Equal(gitclone.SavedHostKeys(keys), gitclone.SavedHostKeys(in.Text("loadedGitSshKnownHosts"))) {
			saveHostKeys = false
		}
	}
	err := models.Update(p.unit.Ctx, p.stack, apiwrite.M(
		"is_git_submodules_enabled", in.Boolean("isGitSubmodulesEnabled", false),
		"is_git_lfs_enabled", in.Boolean("isGitLfsEnabled", false),
		"is_git_shallow_clone_enabled", in.Boolean("isGitShallowCloneEnabled", false)))
	if err == nil && saveHostKeys {
		err = nodestack.SaveHostKeys(p.unit, p.stack.ID, keys)
	}
	return stackSaved(p.Context, "Git settings saved. The next deploy uses them.", nil, err)
})

// SaveStackDNSLabel renames the namespace of the stack in the network of the cluster.
var SaveStackDNSLabel = openedStack(func(p *stackPage) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	renamed, err := nodestack.Rename(p.unit, p.stack.ID, p.Form().Text("dnsLabel"))
	if err != nil {
		return stackSaved(p.Context, "", nil, mappedErrors(err, nil, "dnsLabel"))
	}
	if err := models.Refresh(p.unit.Ctx, p.stack); err != nil {
		return nil, err
	}
	message := "The stack DNS label did not change."
	if renamed {
		message = "Stack DNS label updated. Redeploy the stack so its services reach each other by their names again."
	}
	return stackSaved(p.Context, message, inertia.P("dnsLabel", p.stack.DNSLabel), nil)
})

// RestartStackService restarts one service.
func RestartStackService(c *webauth.Context) (*webauth.Response, error) {
	var acting actingStack
	var service *models.NodeWorkload
	if _, err := openedStack(func(p *stackPage) (_ *webauth.Response, err error) {
		if err := p.need(clusternode.Deploy); err != nil {
			return nil, err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("service", "required|string")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		acting = p.acting()
		service, err = models.First[models.NodeWorkload](p.unit.Ctx, "", "uuid=$1 AND node_stack_id=$2 AND stack_service IS NOT NULL", in.Text("service"), p.stack.ID)
		if err == nil && service == nil {
			err = webauth.Missing("NodeWorkload")
		}
		return nil, err
	})(c); err != nil {
		return nil, err
	}
	changed, err := workload.Restart(c, acting.Service, service.ID, &c.User.ID)
	if err == nil && len(changed.Operations) == 0 {
		err = &workload.Refusal{Message: or(strings.Join(changed.Failures, " "), "No server accepted the restart.")}
	}
	return stackSaved(c, "Restart of "+phpvalue.EscapeHTML(*service.StackService)+" queued.", nil, err)
}

// DeleteStackVolume deletes the data of a shared volume that no service mounts. It sends a command to a server, so it runs outside of a
// transaction.
func DeleteStackVolume(c *webauth.Context) (*webauth.Response, error) {
	var acting actingStack
	uuid := ""
	if _, err := openedStack(func(p *stackPage) (*webauth.Response, error) {
		if err := p.need(clusternode.Delete); err != nil {
			return nil, err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("volume", "required|string")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		acting, uuid = p.acting(), in.Text("volume")
		return nil, nil
	})(c); err != nil {
		return nil, err
	}
	volume, err := workload.DeleteStackVolumeData(c, acting.Service, clusternode.Link(), acting.id, uuid)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return toastError(c, refusal.Message)
	}
	if err != nil {
		return nil, err
	}
	if volume == nil {
		return nil, webauth.Missing("NodeVolume")
	}
	return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Volume deleted.")))
}

// DeleteStack removes the services from each server and then deletes the stack, in the background.
var DeleteStack = openedStack(func(p *stackPage) (*webauth.Response, error) {
	if err := p.need(clusternode.Delete); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("selectedActions", "present|array"), apiwrite.F("selectedActions.*", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := p.EnsurePassword(p.Input.String("password")); err != nil {
		return nil, err
	}
	hasVolumes, err := p.hasVolumes()
	if err != nil {
		return nil, err
	}
	// Without volumes the dialog has no checkbox.
	selected, _ := in.Get("selectedActions").([]any)
	if err := nodestack.QueueDelete(p.unit, p.stack.ID, &p.User.ID, !hasVolumes || slices.Contains(selected, any(deleteVolumes))); err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", p.Path("project.resource.index", p.at()...)))
})
