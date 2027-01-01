// Package clusternode has what every part of Coolify needs to work with Nodes, the servers of a cluster: their operations, access
// rules, SSH connection and reported information. The commands themselves go through nodelink.
package clusternode

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

func init() {
	// PHP also writes the managed DNS records and the network revision of published ports here. In Go, nodenetwork.Queue does both, and a
	// published port always goes to the one server of its application.
	apiwrite.RegisterHook("node", "saved", func(*apiwrite.Unit, *apiwrite.Record) error { return nil })
}

// Link reaches the streams of "coolify server" from the worker and from the server itself.
func Link() nodelink.Link { return nodelink.NewClient(config.Get().Nodes.Socket) }

// Enabled tells whether the instance lets users add Nodes. Nodes that exist work without it, see nodelink.InUse.
func Enabled(ctx context.Context) (bool, error) {
	settings, err := models.Find[models.InstanceSettings](ctx, 0)
	return settings != nil && settings.IsNodesEnabled, err
}

// Metadata is the metadata of the Node, never nil.
func Metadata(node *models.Node) *apiwrite.Map { return object(node.Metadata) }

func object(value *models.JSON) *apiwrite.Map {
	if decoded, ok := value.Decode().(*apiwrite.Map); ok && decoded != nil {
		return decoded
	}
	return apiwrite.M()
}

// MergeMetadata sets keys of the metadata, and other columns, under a row lock. Several writers own different keys, so nobody may
// write back a copy that was read earlier. The write is quiet. The result is nil when the Node is gone.
func MergeMetadata(ctx context.Context, id int64, values, columns *apiwrite.Map) (*models.Node, error) {
	node, err := models.Lock[models.Node](ctx, id)
	if err != nil || node == nil {
		return nil, err
	}
	metadata := Metadata(node)
	copyInto(metadata, values)
	changes := apiwrite.M("metadata", metadata)
	copyInto(changes, columns)
	return node, models.UpdateQuietly(ctx, node, changes)
}

func copyInto(target, values *apiwrite.Map) {
	if values == nil {
		return
	}
	for _, key := range values.Keys() {
		target.Set(key, values.Get(key))
	}
}

// Supports tells whether the Sentinel of the Node reported a capability. known is false before its first connection.
func Supports(node *models.Node, capability string) (supported, known bool) {
	list, known := node.SentinelCapabilities.Decode().([]any)
	return slices.Contains(list, any(capability)), known
}

// SSH is the Node for the SSH runner.
func SSH(node *models.Node) *remote.Server {
	return &remote.Server{
		ID: node.ID, UUID: node.UUID, Name: node.Name, TeamID: node.TeamID, PrivateKeyID: sql.NullInt64{Int64: node.PrivateKeyID, Valid: true},
		User: node.User, IP: node.IP, Port: int(node.Port), IsNode: true,
	}
}

// WithLock runs fn while it holds a lock of the Laravel cache. It holds no transaction, so fn can take minutes. The context of fn
// ends before the lock does. It returns apiwrite.ErrLockTimeout when another holder keeps the lock longer than wait.
func WithLock(ctx context.Context, s *apiwrite.Service, key string, ttl, wait time.Duration, fn func(ctx context.Context) error) error {
	cache, err := s.Cache()
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(wait); ; {
		taken := time.Now()
		release, ok, err := cache.Lock(ctx, key, ttl)
		if err != nil {
			return err
		}
		if ok {
			defer release()
			ctx, cancel := context.WithDeadline(ctx, taken.Add(ttl-3*time.Second))
			defer cancel()
			return fn(ctx)
		}
		if !time.Now().Before(deadline) {
			return apiwrite.ErrLockTimeout
		}
		if err := phpvalue.Sleep(ctx, 250*time.Millisecond); err != nil {
			return err
		}
	}
}

// DeploymentStatus is the label of an operation or a build as a deployment, with the type of its badge.
func DeploymentStatus(status string) (label, badge string) {
	switch status {
	case Queued, Dispatched:
		return "Queued", "warning"
	case Running, Verifying:
		return "In progress", "warning"
	case Succeeded:
		return "Success", "success"
	case Failed:
		return "Failed", "error"
	case TimedOut:
		return "Timed out", "error"
	case Cancelled:
		return "Cancelled", "neutral"
	}
	return "Uncertain", "warning"
}
