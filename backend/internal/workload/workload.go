// Package workload has the applications of a cluster: it creates one from a Docker image, deploys it through the desired set of
// Sentinel, and reads its containers and logs.
//
// No function here checks a session. The comment of each exported function says what its caller must check.
package workload

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"app/internal/apiwrite"
	"app/models"
	"go.laravel.com/crypt"
	"go.laravel.com/str"
)

const (
	deployCommand       = "workload.deploy.v1"
	lifecycleCommand    = "workload.lifecycle.v1"
	reconcileCapability = "workload.reconcile.v1"
	rollingCapability   = "workload.rolling_deploy.v1"
	resourcesCapability = "workload.resources.v1"
	logsCapability      = "container.logs.v1"

	running = "running" // desired_state, and the state of a container
	stopped = "stopped"
	removed = "removed"

	mainSlot = "main" // A workload has two container names and addresses, so that a new container can start beside the old one.
	nextSlot = "next"
)

func init() {
	apiwrite.RegisterHook("node_workload", "creating", func(_ *apiwrite.Unit, workload *apiwrite.Record) error {
		for _, provider := range []string{"github", "gitlab", "bitbucket", "gitea"} {
			field := "manual_webhook_secret_" + provider
			if workload.Get(field) != nil {
				continue
			}
			if err := workload.Set(field, str.Random(40)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Refusal is an answer for the user: the text of a page or of the API. Every other error is a failure of Coolify.
type Refusal struct {
	Message string
	Denied  bool // The user has no access. A 403 for the API, and a 422 for the others.
}

func (r *Refusal) Error() string { return r.Message }

func refuse(format string, args ...any) error { return &Refusal{Message: fmt.Sprintf(format, args...)} }

func refused(err error) (*Refusal, bool) {
	var refusal *Refusal
	return refusal, errors.As(err, &refusal)
}

// setID is the ID of a placement in the set of Sentinel and in the names and labels of its containers.
func setID(uuid string, instance int64) string {
	if instance > 1 {
		return fmt.Sprintf("%s-%d", uuid, instance)
	}
	return uuid
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

var replicaID = regexp.MustCompile(`^([^-]+)-([1-9]\d{0,3})$`)

func splitSetID(id string) (uuid string, instance int64) {
	if match := replicaID.FindStringSubmatch(id); match != nil {
		instance, _ = strconv.ParseInt(match[2], 10, 64)
		return match[1], instance
	}
	return id, 1
}

func containerName(setID, slot string) string { return "coolify-" + setID + "-" + slot }

// ContainerNames are NodeWorkload::containerNames(): both slots of a replica, main first.
func ContainerNames(workload *models.NodeWorkload, instance int64) []string {
	id := setID(workload.UUID, instance)
	return []string{containerName(id, mainSlot), containerName(id, nextSlot)}
}

// placement is a row of node_workload_nodes. It has no ID, so it has no model.
type placement struct {
	Workload int64   `db:"node_workload_id"`
	Node     int64   `db:"node_id"`
	Instance int64   `db:"instance"`
	MainIP   *string `db:"container_ip"`
	NextIP   *string `db:"next_container_ip"`
}

func (p *placement) address(slot string) string {
	if slot == nextSlot {
		return text(p.NextIP)
	}
	return text(p.MainIP)
}

func placements(ctx context.Context, condition string, args ...any) ([]*placement, error) {
	return models.Select[placement](ctx, "SELECT node_workload_id, node_id, instance, container_ip, next_container_ip FROM node_workload_nodes WHERE "+
		condition+" ORDER BY node_id, node_workload_id, instance", args...)
}

func latestRevision(ctx context.Context, workload int64) (*models.NodeWorkloadRevision, error) {
	return models.First[models.NodeWorkloadRevision](ctx, "id DESC", "node_workload_id=$1", workload)
}

// openMap reads an encrypted:array column. It is never nil.
func openMap(key *crypt.Encrypter, secret *models.Secret) (*apiwrite.Map, error) {
	raw, err := secret.Open(key)
	if err != nil || raw == "" {
		return apiwrite.M(), err
	}
	value, err := apiwrite.Decode([]byte(raw))
	if err != nil {
		return nil, err
	}
	if m, ok := value.(*apiwrite.Map); ok && m != nil {
		return m, nil
	}
	return apiwrite.M(), nil
}

func object(value *models.JSON) *apiwrite.Map {
	if m, ok := value.Decode().(*apiwrite.Map); ok && m != nil {
		return m
	}
	return apiwrite.M()
}

func child(m *apiwrite.Map, key string) *apiwrite.Map {
	if value, ok := m.Get(key).(*apiwrite.Map); ok && value != nil {
		return value
	}
	return apiwrite.M()
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func plain[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

// optional is null for an empty text.
func optional(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// IsDatabase tells whether a workload is a database.
func IsDatabase(workload *models.NodeWorkload) bool { return text(workload.DatabaseType) != "" }

// SupportsMaintenanceMode is NodeWorkload::supportsMaintenanceMode(): an application, not a database, a preview or a
// service of a stack (decision 0052).
func SupportsMaintenanceMode(workload *models.NodeWorkload) bool {
	return !IsDatabase(workload) && workload.PreviewOfID == nil && workload.NodeStackID == nil
}
