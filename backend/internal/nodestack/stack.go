package nodestack

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
)

const maxLabel = 50

var errGone = &workload.Refusal{Message: "The stack no longer exists."}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func optional(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func orNil(value *apiwrite.Map) any {
	if value == nil {
		return nil
	}
	return value
}

func refused(err error) (*workload.Refusal, bool) { return errors.AsType[*workload.Refusal](err) }

// explain makes an error about a value of the file an answer that names the service.
func explain(service string, err error) error {
	invalid, isInvalid := errors.AsType[*workload.Invalid](err)
	validation, isValidation := errors.AsType[*apiwrite.ValidationError](err)
	switch {
	case isInvalid:
		return refuse("The service %s: %s", service, invalid.Error())
	case isValidation:
		return refuse("The service %s: %s", service, validation.Message)
	case errors.Is(err, envvars.ErrExists):
		return refuse("The service %s has an environment variable two times.", service)
	}
	return err
}

// dependencies are the services that must start first, by service. A service with a profile does not run, so nothing waits for it.
func (f *File) dependencies() map[string][]Dependency {
	running := f.running()
	list := map[string][]Dependency{}
	for _, service := range running {
		list[service.name] = slices.DeleteFunc(dependencies(service.Get("depends_on")), func(d Dependency) bool {
			return !slices.ContainsFunc(running, func(other definition) bool { return other.name == d.Service })
		})
	}
	return list
}

// cycle gives the services that wait for each other, or nil.
func (f *File) cycle() []string {
	waits, done := f.dependencies(), map[string]bool{}
	var visit func(name string, path []string) []string
	visit = func(name string, path []string) []string {
		if at := slices.Index(path, name); at >= 0 {
			return append(slices.Clone(path[at:]), name)
		}
		if done[name] {
			return nil
		}
		for _, dependency := range waits[name] {
			if found := visit(dependency.Service, append(slices.Clone(path), name)); found != nil {
				return found
			}
		}
		done[name] = true
		return nil
	}
	for _, service := range f.running() {
		if found := visit(service.name, nil); found != nil {
			return found
		}
	}
	return nil
}

func labelsOf(ctx context.Context, cluster int64) ([]string, error) {
	return models.Pluck[models.NodeStack, string](ctx, "dns_label", "id", "node_cluster_id=$1", cluster)
}

// uniqueLabel is the namespace of a new stack in the network. The caller holds the lock of the cluster.
func uniqueLabel(ctx context.Context, cluster int64, name string) (string, error) {
	base := php.Slug(name)
	base = strings.TrimRight(base[:min(len(base), maxLabel)], "-")
	if base == "" {
		base = "stack"
	}
	used, err := labelsOf(ctx, cluster)
	label := base
	for suffix := 2; slices.Contains(used, label) || slices.Contains(nodenetwork.ReservedNamespaces, label); suffix++ {
		label = fmt.Sprintf("%s-%d", base, suffix)
	}
	return label, err
}

var validLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,48}[a-z0-9])?$`)

// Rename changes the namespace of the stack in the network. The names change at once, but the services find each other by their short
// names only after the next deployment. An error for the field dns_label is a *workload.Invalid.
//
// The caller checks that the user may change the stack.
func Rename(u *apiwrite.Unit, id int64, label string) (renamed bool, err error) {
	invalid := func(message string) (bool, error) {
		errs := apiwrite.NewErrors()
		errs.Add("dns_label", message)
		return false, &workload.Invalid{Errors: errs}
	}
	label = strings.ToLower(strings.TrimSpace(label))
	switch {
	case !validLabel.MatchString(label):
		return invalid("Use lowercase letters, numbers, and hyphens, at most 50. Do not start or end with a hyphen.")
	case slices.Contains(nodenetwork.ReservedNamespaces, label):
		return invalid("This label is reserved. Do not use " + strings.Join(nodenetwork.ReservedNamespaces, ", ") + ".")
	}
	found, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", id)
	if err != nil || found == nil {
		return false, errors.Join(err, errGone)
	}
	if _, err := models.Lock[models.NodeCluster](u.Ctx, found.NodeClusterID); err != nil {
		return false, err
	}
	stack, err := models.Lock[models.NodeStack](u.Ctx, id)
	if err != nil {
		return false, err
	}
	if stack == nil {
		return false, errGone
	}
	if stack.DNSLabel == label {
		return false, nil
	}
	used, err := labelsOf(u.Ctx, stack.NodeClusterID)
	if err != nil {
		return false, err
	}
	if slices.Contains(used, label) {
		return invalid("Another stack of this cluster uses this label.")
	}
	if err := models.Update(u.Ctx, stack, apiwrite.M("dns_label", label)); err != nil {
		return false, err
	}
	_, err = nodenetwork.Queue(u, stack.NodeClusterID)
	return true, err
}

// Services are the applications of the stack that belong to a service of its Compose file, by the order of their creation.
func Services(ctx context.Context, stack int64) ([]*models.NodeWorkload, error) {
	return models.List[models.NodeWorkload](ctx, "id", "node_stack_id=$1 AND stack_service IS NOT NULL", stack)
}
