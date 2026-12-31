package nodeadmin

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/internal/nodesetup"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

const (
	// CommandType is UpgradeSentinel::COMMAND_TYPE.
	CommandType = "sentinel.upgrade.v1"

	healthCheckInterval = 2 * time.Second
	maxReconnectTimeout = 300

	installTimeout  = 10 * time.Minute
	rollbackTimeout = 2 * time.Minute
)

// Refusal is a reason for the user that an action of a Node page or the API shows.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// ReconnectTimeoutSeconds is UpgradeSentinel::reconnectTimeoutSeconds().
func ReconnectTimeoutSeconds() int {
	value := maxReconnectTimeout
	if raw := strings.TrimSpace(os.Getenv("SENTINEL_UPGRADE_RECONNECT_TIMEOUT_SECONDS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			value = parsed
		}
	}
	if value < 10 {
		value = 10
	}
	if value > maxReconnectTimeout {
		value = maxReconnectTimeout
	}
	return value
}

// Start creates the upgrade operation for a Node inside u. It refuses a Node that has another active operation,
// when no release is valid, or when Sentinel is current.
func Start(u *apiwrite.Unit, node *models.Node, requester *int64) (*models.NodeOperation, error) {
	release, err := LatestRelease(u.Ctx)
	if err != nil {
		return nil, err
	}
	if release == nil {
		return nil, Refusal("No valid Sentinel release is available. Try again later.")
	}
	if !NeedsUpgrade(node, release) {
		return nil, Refusal("Sentinel on this server is already up to date.")
	}
	current, err := models.Lock[models.Node](u.Ctx, node.ID)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, Refusal("The server no longer exists.")
	}
	active, err := models.Exists[models.NodeOperation](u.Ctx, "node_id=$1 AND status IN ('queued','dispatched','running','verifying','uncertain')", current.ID)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, Refusal("Another operation is active on this server. Wait for it to finish, then upgrade Sentinel.")
	}
	return newUpgrade(u, current, release, requester)
}

func newUpgrade(u *apiwrite.Unit, node *models.Node, release *Release, requester *int64) (*models.NodeOperation, error) {
	operation, _, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
		Node: node.ID, Requester: requester, Command: CommandType, Key: "sentinel-upgrade:" + phpvalue.UUID(),
		Request: apiwrite.M("version", release.Version, "digest", release.Digest, "image", release.Image, "previous_version", phpvalue.OrNil(RunningVersion(node))),
	})
	return operation, err
}

// Job runs a queued upgrade operation.
func Job(operation int64) handoff.Job {
	return handoff.Job{Class: `App\Jobs\UpgradeNodeSentinelJob`, Args: handoff.Args{"operationId": operation}}
}

// Upgrade runs a queued upgrade operation to a final state.
func Upgrade(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64) error {
	ctx = s.Context(ctx)
	var operation *models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		operation, err = models.First[models.NodeOperation](u.Ctx, "", "id=$1", operationID)
		if err != nil || operation == nil || operation.CommandType != CommandType || clusternode.Final(operation.Status) {
			return err
		}
		if operation.Status != clusternode.Queued {
			return nil
		}
		_, err = clusternode.Transition(u, operation.ID, clusternode.Dispatched, nil)
		if errors.Is(err, clusternode.ErrTransition) {
			operation = nil
			return nil
		}
		if err != nil {
			return err
		}
		operation, err = clusternode.Transition(u, operation.ID, clusternode.Running, nil)
		return err
	})
	if err != nil || operation == nil {
		return err
	}
	request := object(&operation.Request)
	version := apiwrite.String(request.Get("version"))
	previousVersion := request.Get("previous_version")
	image := apiwrite.String(request.Get("image"))
	result := apiwrite.M("version", version, "previous_version", previousVersion, "image", image)

	var node *models.Node
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		node, err = models.First[models.Node](u.Ctx, "", "id=$1", operation.NodeID)
		return err
	})
	if err != nil {
		return err
	}
	if node == nil {
		return fail(ctx, s, operation.ID, "The server no longer exists.", result)
	}
	if enabled, err := clusternode.Enabled(ctx); err != nil {
		return err
	} else if !enabled {
		return fail(ctx, s, operation.ID, "Sentinel upgrades are not available on this instance.", result)
	}
	previousImage := InstalledImage(node)
	if err := nodesetup.InstallSentinel(ctx, s, node); err != nil {
		return fail(ctx, s, operation.ID, "Sentinel "+version+" could not be installed. The previous version is still installed. "+err.Error(), result)
	}
	if err := verify(ctx, s, operation.ID, result); err != nil {
		return err
	}
	if !waitForReconnect(ctx, s, link, node.ID, version) {
		within := phptime.InWords(int64(ReconnectTimeoutSeconds()), 2)
		err := rollback(ctx, s, node)
		if err == nil {
			result.Set("rolled_back", true)
			message := "Sentinel " + version + " did not reconnect with its capabilities within " + within + ". The previous version was restored."
			if saveErr := s.InTx(ctx, func(u *apiwrite.Unit) error {
				_, err := clusternode.MergeMetadata(u.Ctx, node.ID, apiwrite.M("sentinel_host_image", phpvalue.OrNil(previousImage)), nil)
				return err
			}); saveErr != nil {
				return saveErr
			}
			return fail(ctx, s, operation.ID, message, result)
		}
		result.Set("rolled_back", false)
		message := "Sentinel " + version + " did not reconnect with its capabilities within " + within + ". Restoring the previous version failed: " + err.Error()
		return fail(ctx, s, operation.ID, message, result)
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil || current == nil {
			return err
		}
		if err := models.UpdateQuietly(u.Ctx, current, apiwrite.M("sentinel_version", version)); err != nil {
			return err
		}
		_, err = clusternode.Transition(u, operation.ID, clusternode.Succeeded, apiwrite.M("result", result))
		if errors.Is(err, clusternode.ErrTransition) {
			return nil
		}
		return err
	})
}

func verify(ctx context.Context, s *apiwrite.Service, operationID int64, result *apiwrite.Map) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil || clusternode.Final(operation.Status) {
			return err
		}
		if operation.Status == clusternode.Running {
			_, err = clusternode.Transition(u, operationID, clusternode.Verifying, apiwrite.M("result", result))
			if errors.Is(err, clusternode.ErrTransition) {
				return nil
			}
			return err
		}
		return nil
	})
}

// waitForReconnect waits until the new Sentinel has a connection, reported its commands, and answers one of them. The record of the Node
// alone can still be from the old Sentinel.
func waitForReconnect(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64, version string) bool {
	for deadline := time.Now().Add(time.Duration(ReconnectTimeoutSeconds()) * time.Second); ; {
		var node *models.Node
		err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
			node, err = models.Find[models.Node](u.Ctx, id)
			return err
		})
		if err == nil && node != nil && node.IsReachable && RunningVersion(node) == version {
			capabilities, _ := node.SentinelCapabilities.Decode().([]any)
			if answered, _, err := TestConnection(ctx, link, node); err == nil && answered == version && len(capabilities) > 0 {
				return true
			}
		}
		if time.Now().After(deadline) || phpvalue.Sleep(ctx, healthCheckInterval) != nil {
			return false
		}
	}
}

func fail(ctx context.Context, s *apiwrite.Service, operationID int64, message string, result *apiwrite.Map) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil || clusternode.Final(operation.Status) {
			return err
		}
		errorText := clusternode.Limit(Redact(message), 2000)
		_, err = clusternode.Transition(u, operationID, clusternode.Failed, apiwrite.M("result", result, "error", errorText))
		if errors.Is(err, clusternode.ErrTransition) {
			return nil
		}
		return err
	})
}

// UpgradeNodeFailed is UpgradeNodeSentinelJob::failed().
func UpgradeNodeFailed(ctx context.Context, s *apiwrite.Service, operationID int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil || clusternode.Final(operation.Status) {
			return err
		}
		_, err = clusternode.Transition(u, operationID, clusternode.Failed, apiwrite.M("error", "The Sentinel upgrade stopped before completion. Check the Sentinel version on the server."))
		if errors.Is(err, clusternode.ErrTransition) {
			return nil
		}
		return err
	})
}

func rollback(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	_, err := runScript(ctx, s, node, rollbackScript, rollbackTimeout)
	return err
}

const rollbackScript = `set -eu
umask 077

if [ ! -f /usr/local/bin/sentinel.previous ]; then
    echo 'No previous Sentinel binary is available to restore.' >&2
    exit 1
fi

chmod 0755 /usr/local/bin/sentinel.previous
mv -f /usr/local/bin/sentinel.previous /usr/local/bin/sentinel
if [ -f /etc/coolify/sentinel.env.previous ]; then
    chmod 0600 /etc/coolify/sentinel.env.previous
    mv -f /etc/coolify/sentinel.env.previous /etc/coolify/sentinel.env
fi
if [ -f /etc/systemd/system/sentinel.service.previous ]; then
    chmod 0644 /etc/systemd/system/sentinel.service.previous
    mv -f /etc/systemd/system/sentinel.service.previous /etc/systemd/system/sentinel.service
fi
systemctl daemon-reload
systemctl restart sentinel.service
systemctl is-active --quiet sentinel.service
# The discovery DNS runs the same binary, so it must run the restored version too.
systemctl try-restart coolify-discovery-dns.service || true
`

// ClusterNodesToUpgrade is UpgradeSentinel::clusterNodesToUpgrade().
func ClusterNodesToUpgrade(ctx context.Context, cluster *models.NodeCluster, release *Release) ([]*models.Node, error) {
	if release == nil {
		return nil, nil
	}
	nodes, err := models.ListOwned[models.Node](ctx, cluster.TeamID, "name, id", "node_cluster_id=$2 AND is_usable", cluster.ID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(nodes, func(node *models.Node) bool { return !NeedsUpgrade(node, release) }), nil
}

// ClusterUpgradeIsActive is UpgradeSentinel::clusterUpgradeIsActive().
func ClusterUpgradeIsActive(ctx context.Context, clusterID int64) (bool, error) {
	return models.Exists[models.NodeOperation](ctx, `command_type=$1 AND status IN ('queued','dispatched','running','verifying','uncertain')
 AND node_id IN (SELECT id FROM nodes WHERE node_cluster_id=$2)`, CommandType, clusterID)
}

// ClusterVersionFailedRecently is UpgradeSentinel::clusterVersionFailedRecently().
func ClusterVersionFailedRecently(ctx context.Context, clusterID int64, version string, now time.Time) (bool, error) {
	return models.Exists[models.NodeOperation](ctx, `command_type=$1 AND status IN ('failed','timed_out','uncertain') AND created_at>$2
 AND request->>'version'=$3 AND node_id IN (SELECT id FROM nodes WHERE node_cluster_id=$4)`, CommandType, now.Add(-24*time.Hour), version, clusterID)
}

// UpgradeCluster upgrades the Nodes of a cluster one at a time and stops at the first failure.
func UpgradeCluster(ctx context.Context, s *apiwrite.Service, link nodelink.Link, clusterID int64, userID *int64) error {
	ctx = s.Context(ctx)
	var cluster *models.NodeCluster
	allowed := true
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		cluster, err = models.First[models.NodeCluster](u.Ctx, "", "id=$1", clusterID)
		if err != nil || cluster == nil {
			return err
		}
		if userID != nil {
			allowed, err = AdminOfTeam(u.Ctx, *userID, cluster.TeamID)
		}
		return err
	})
	if err != nil || cluster == nil || !allowed {
		return err
	}
	release, err := LatestRelease(ctx)
	if err != nil || release == nil {
		return err
	}
	active, err := ClusterUpgradeIsActive(ctx, cluster.ID)
	if err != nil || active {
		return err
	}
	nodes, err := ClusterNodesToUpgrade(ctx, cluster, release)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		var operation *models.NodeOperation
		startErr := s.InTx(ctx, func(u *apiwrite.Unit) error {
			fresh, err := models.First[models.Node](u.Ctx, "", "id=$1", node.ID)
			if err != nil {
				return err
			}
			if fresh == nil {
				return Refusal("The server no longer exists.")
			}
			if userID != nil {
				admin, err := AdminOfTeam(u.Ctx, *userID, fresh.TeamID)
				if err != nil {
					return err
				}
				if !admin {
					return Refusal("You are not allowed to upgrade Sentinel on this server.")
				}
			}
			if !fresh.IsReachable {
				return Refusal("Sentinel on this server is not connected, so it was not upgraded. Fix the connection, then upgrade the cluster again.")
			}
			operation, err = Start(u, fresh, userID)
			return err
		})
		if startErr != nil {
			if err := recordFailure(ctx, s, node.ID, release, startErr.Error(), userID); err != nil {
				return err
			}
			return nil
		}
		if err := Upgrade(ctx, s, link, operation.ID); err != nil {
			return err
		}
		var status string
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			current, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1", operation.ID)
			if err == nil && current != nil {
				status = current.Status
			}
			return err
		}); err != nil {
			return err
		}
		if status != clusternode.Succeeded {
			return nil
		}
	}
	return nil
}

func recordFailure(ctx context.Context, s *apiwrite.Service, nodeID int64, release *Release, message string, requester *int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
		if err != nil || node == nil {
			return err
		}
		operation, err := newUpgrade(u, node, release, requester)
		if err != nil {
			return err
		}
		_, err = clusternode.Transition(u, operation.ID, clusternode.Failed, apiwrite.M("result", apiwrite.M("version", release.Version, "previous_version", phpvalue.OrNil(RunningVersion(node))), "error", Redact(message)))
		return err
	})
}

// AdminOfTeam tells whether the user is an admin or the owner of the team.
func AdminOfTeam(ctx context.Context, userID, teamID int64) (bool, error) {
	return models.Exists[models.Team](ctx, `id=$1 AND id IN (SELECT team_id FROM team_user WHERE user_id=$2 AND role IN ('admin','owner'))`, teamID, userID)
}

func runScript(ctx context.Context, s *apiwrite.Service, node *models.Node, script string, timeout time.Duration) (string, error) {
	encoded := base64.StdEncoding.EncodeToString([]byte(script))
	command := "printf %s " + remote.Quote(encoded) + " | base64 -d | bash"
	out, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{command}, remote.Opts{Timeout: timeout, DisableMultiplexing: true})
	return out.Text, err
}

func object(value *models.JSON) *apiwrite.Map {
	if decoded, ok := value.Decode().(*apiwrite.Map); ok && decoded != nil {
		return decoded
	}
	return apiwrite.M()
}
