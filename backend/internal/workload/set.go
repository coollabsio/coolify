package workload

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/registrylogins"
	"app/models"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"go.laravel.com/crypt"
)

const (
	sendTime = 130 * time.Second // The answer of Sentinel to a set does not wait for the containers.
	setSends = 3
	lockTime = setSends*sendTime + 30*time.Second
	lockWait = time.Minute
)

// entry is a placement in the desired set of a Node.
type entry struct {
	row           *models.NodeWorkloadSetEntry
	id            string
	workload      *models.NodeWorkload
	revision      *models.NodeWorkloadRevision
	configuration *apiwrite.Map
	operation     string // UUID, or empty.
	stopTimeout   *uint32
	place         *placement
	// complete is false for an entry with a part that does not exist here yet, such as a volume or a secret. Sentinel has it from
	// PHP. It stays in the set with its stored hash, and is never sent.
	complete bool
	ports    []nodenetwork.PublishedPort // Sentinel opens them on this Node for the container that runs.
	hash     string
}

// desiredSet is what the Node must run, as the database has it.
type desiredSet struct {
	key       *crypt.Encrypter
	node      *models.Node
	entries   []*entry
	removed   []string // Placements that are gone since the last send.
	hash      string
	instance  string // instance_uuid
	locations map[int64][2]string
	search    map[int64]string // The search domain of a stack service.
}

// loadSet reads the set under the lock of the Node, deletes the entries of placements that are gone, and stores new entry hashes.
func loadSet(u *apiwrite.Unit, key *crypt.Encrypter, node *models.Node) (*desiredSet, error) {
	rows, err := models.List[models.NodeWorkloadSetEntry](u.Ctx, "id", "node_id=$1", node.ID)
	if err != nil {
		return nil, err
	}
	var workloadIDs, revisionIDs, operationIDs []int64
	for _, row := range rows {
		workloadIDs, revisionIDs = append(workloadIDs, row.NodeWorkloadID), append(revisionIDs, row.NodeWorkloadRevisionID)
		if row.NodeOperationID != nil {
			operationIDs = append(operationIDs, *row.NodeOperationID)
		}
	}
	workloads, err := models.Related[models.NodeWorkload](u.Ctx, workloadIDs)
	if err != nil {
		return nil, err
	}
	revisions, err := models.Related[models.NodeWorkloadRevision](u.Ctx, revisionIDs)
	if err != nil {
		return nil, err
	}
	operations, err := models.Related[models.NodeOperation](u.Ctx, operationIDs)
	if err != nil {
		return nil, err
	}
	placed, err := placements(u.Ctx, "node_id=$1", node.ID)
	if err != nil {
		return nil, err
	}
	var ports []nodenetwork.PublishedPort
	if node.NodeClusterID != nil {
		if ports, err = nodenetwork.PublishedPorts(u.Ctx, *node.NodeClusterID); err != nil {
			return nil, err
		}
	}

	set := &desiredSet{key: key, node: node, locations: map[int64][2]string{}, search: map[int64]string{}}
	for _, row := range rows {
		e := &entry{row: row, workload: workloads[row.NodeWorkloadID], revision: revisions[row.NodeWorkloadRevisionID]}
		if at := slices.IndexFunc(placed, func(p *placement) bool { return p.Workload == row.NodeWorkloadID && p.Instance == row.Instance }); at >= 0 {
			e.place = placed[at]
		}
		if e.workload != nil {
			e.id = setID(e.workload.UUID, row.Instance)
		}
		if e.workload == nil || e.revision == nil || e.place == nil || e.workload.DesiredState == removed {
			if err := models.Delete(u.Ctx, row); err != nil {
				return nil, err
			}
			if e.id != "" {
				set.removed = append(set.removed, e.id)
			}
			continue
		}
		if row.NodeOperationID != nil && operations[*row.NodeOperationID] != nil {
			operation := operations[*row.NodeOperationID]
			e.operation = operation.UUID
			// The stop of a move gives the application more time to write its data. It belongs to the operation, which the hash has.
			if seconds := apiwrite.Int(object(&operation.Request).Get("stop_timeout_seconds")); seconds > 0 && row.DesiredState != running {
				timeout := uint32(seconds)
				e.stopTimeout = &timeout
			}
		}
		if e.configuration, err = openMap(key, &e.revision.Configuration); err != nil {
			return nil, err
		}
		if row.Instance == 1 && row.DesiredState == running {
			e.ports = slices.DeleteFunc(slices.Clone(ports), func(port nodenetwork.PublishedPort) bool {
				return port.Workload != row.NodeWorkloadID || port.Node != node.ID
			})
		}
		if e.complete, err = e.isComplete(key); err != nil {
			return nil, err
		}
		if !e.complete {
			if e.hash = text(row.EntryHash); e.hash != "" { // Without a hash it was never sent, so it is not in the set.
				set.entries = append(set.entries, e)
			}
			continue
		}
		if e.hash, err = e.computeHash(); err != nil {
			return nil, err
		}
		if e.hash != text(row.EntryHash) {
			if err := models.UpdateQuietly(u.Ctx, row, apiwrite.M("entry_hash", e.hash)); err != nil {
				return nil, err
			}
		}
		set.entries = append(set.entries, e)
	}
	slices.SortFunc(set.entries, func(a, b *entry) int { return cmp.Compare(a.id, b.id) })
	sum := sha256.New()
	for _, e := range set.entries {
		fmt.Fprintf(sum, "%s %s\n", e.id, e.hash)
	}
	set.hash = hex.EncodeToString(sum.Sum(nil))
	return set, set.loadLabels(u)
}

func (e *entry) isComplete(key *crypt.Encrypter) (bool, error) {
	if text(e.revision.Image) == "" {
		return false, nil
	}
	for _, name := range e.configuration.Keys() {
		if !slices.Contains(knownSettings, name) {
			return false, nil
		}
	}
	for _, secret := range []*models.Secret{e.revision.Secrets, e.revision.FileContents} {
		if _, err := openMap(key, secret); err != nil {
			return false, err
		}
	}
	return true, nil
}

// computeHash is the hash of an entry as PHP makes it, so that a change of the runtime does not send the set again.
func (e *entry) computeHash() (string, error) {
	values := []any{
		e.id, e.revision.UUID, e.revision.ConfigurationHash, e.row.DesiredState, e.row.NetworkRevision, containerName(e.id, e.row.ContainerSlot),
		optional(e.replaces()), optional(e.operation), e.row.Redeploy, e.row.PullPolicy,
	}
	if len(e.ports) > 0 {
		list := make([]any, len(e.ports))
		for i, port := range e.ports {
			list[i] = apiwrite.M("protocol", port.Protocol, "host_port", port.Host, "container_port", port.Container, "source_cidrs", port.Sources)
		}
		local := apiwrite.M("published_ports", list)
		if address := e.replacesAddress(); address != "" {
			local.Set("replaces_container_ip", address)
		}
		values = append(values, local)
	}
	raw, err := apiwrite.Encode(values)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (e *entry) replaces() string {
	if text(e.row.ReplacesSlot) == "" {
		return ""
	}
	return containerName(e.id, *e.row.ReplacesSlot)
}

// replacesAddress is where the ports go until the new container is healthy.
func (e *entry) replacesAddress() string {
	if text(e.row.ReplacesSlot) == "" {
		return ""
	}
	return e.place.address(*e.row.ReplacesSlot)
}

// setChange tells Sentinel what one caller changed. The rest of the set stays as Sentinel has it.
type setChange struct {
	puts     []string
	removes  []string // Lose their containers, also when the set does not have them.
	releases []string // Leave the set and keep their containers.
}

type setResult struct {
	sent       bool // False when Sentinel did not get it, or when nobody knows. It gets the set when it connects again.
	accepted   bool
	generation int64
}

// changeSet changes the desired set of a Node and sends it. fn makes the change in a transaction that holds the locks of the
// cluster and the Node. Only one change for a Node runs at a time.
//
// The new generation is stored before the send. When the send gets lost, Sentinel reports an older generation, and SyncSet follows.
func changeSet(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node int64, fn func(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node) (setChange, error)) (result setResult, err error) {
	err = withSetLock(ctx, s, node, func(ctx context.Context) error {
		result, err = sendSet(ctx, s, link, node, 0, func(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node) (*setChange, error) {
			change, err := fn(u, cluster, node)
			return &change, err
		})
		return err
	})
	return result, err
}

func withSetLock(ctx context.Context, s *apiwrite.Service, node int64, fn func(ctx context.Context) error) error {
	return clusternode.WithLock(ctx, s, fmt.Sprintf("node-workload-set:%d", node), lockTime, lockWait, fn)
}

// SyncSet makes the Sentinel of a Node confirm its set, and sends the full set when it has another one. The answer has the last
// status of each workload, so this also ends the operations whose status event got lost. With incomplete it does not ask first, because
// Sentinel confirms its stored set also when it lost the secret values of an entry.
func SyncSet(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node int64, incomplete bool) error {
	return withSetLock(ctx, s, node, func(ctx context.Context) error {
		if !incomplete {
			if confirmed, err := confirmSet(ctx, s, link, node); err != nil || confirmed {
				return err
			}
		}
		result, err := sendSet(ctx, s, link, node, 0, nil)
		if err == nil && result.sent && !result.accepted {
			// The missing entries are on the Node only when PHP sends them, because this program cannot build them yet.
			err = fmt.Errorf("server %d does not have all workloads of its set, and this version of Coolify cannot send them again", node)
		}
		return err
	})
}

// confirmSet returns true when nothing is left to do.
func confirmSet(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64) (done bool, err error) {
	var request *controlv1.WorkloadReconcileRequest
	var uuid string
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Lock[models.Node](u.Ctx, id)
		if err != nil {
			return err
		}
		if node == nil || !connected(node) {
			done = true
			return nil
		}
		set, err := loadSet(u, s.Crypt, node)
		if err != nil {
			return err
		}
		uuid = node.UUID
		switch {
		case node.WorkloadSetGeneration == 0:
			done = len(set.entries) == 0 && len(set.removed) == 0
		case set.hash == text(node.WorkloadSetHash):
			request = &controlv1.WorkloadReconcileRequest{Generation: uint64(node.WorkloadSetGeneration), SetHash: set.hash}
		}
		return nil
	})
	if err != nil || done || request == nil {
		return done, err
	}
	answer, err := reconcile(ctx, link, uuid, request)
	if err != nil {
		return offline(err), unlessOffline(err)
	}
	return answer.Accepted, storeStatuses(ctx, s, id, answer.Statuses)
}

// sendSet sends a change, or the full set when change is nil. After a refusal it sends the full set, because Sentinel lost an
// earlier change or its own state. known is the generation that Sentinel reported. The caller holds the lock of the set.
func sendSet(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id, known int64, change func(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node) (*setChange, error)) (result setResult, err error) {
	var foreign []string
	for try := 0; try < setSends; try++ {
		var request *controlv1.WorkloadReconcileRequest
		var uuid string
		var ids []string
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			cluster, node, err := lockNode(u.Ctx, id)
			if err != nil {
				return err
			}
			if node == nil {
				return refuse("The server no longer exists.")
			}
			var part *setChange
			if try == 0 && change != nil {
				if part, err = change(u, cluster, node); err != nil {
					return err
				}
			}
			set, err := loadSet(u, s.Crypt, node)
			if err != nil {
				return err
			}
			for _, e := range set.entries {
				ids = append(ids, e.id)
			}
			generation := max(node.WorkloadSetGeneration, known) + 1
			if request, err = set.request(u, generation, part, foreign); err != nil {
				return err
			}
			if connected(node) {
				uuid = node.UUID
			}
			result.generation = generation
			return models.UpdateQuietly(u.Ctx, node, apiwrite.M("workload_set_generation", generation, "workload_set_hash", set.hash))
		})
		if err != nil {
			return result, err
		}
		if uuid == "" {
			return result, nil
		}
		answer, err := reconcile(ctx, link, uuid, request)
		if err != nil {
			return result, unlessOffline(err)
		}
		result.sent, result.accepted = true, answer.Accepted
		if err := storeStatuses(ctx, s, id, answer.Statuses); err != nil || answer.Accepted {
			return result, err
		}
		known, foreign = int64(answer.Generation), nil
		for _, status := range answer.Statuses {
			if !slices.Contains(ids, status.WorkloadId) {
				foreign = append(foreign, status.WorkloadId)
			}
		}
	}
	return result, nil
}

// login reads the registry credential of an entry for its image. The login is read from the database for each send.
func (set *desiredSet) login(u *apiwrite.Unit, e *entry) (*registrylogins.Secret, error) {
	return imageLogin(u, set.key, set.node, e.workload, text(e.revision.Image))
}

// request makes the message for a part of the set, or for all of it when part is nil. The registry login of an entry is
// read again here, inside the transaction that builds the message.
func (set *desiredSet) request(u *apiwrite.Unit, generation int64, part *setChange, foreign []string) (*controlv1.WorkloadReconcileRequest, error) {
	request := &controlv1.WorkloadReconcileRequest{Generation: uint64(generation), SetHash: set.hash, Full: part == nil, Removes: set.removed}
	if part != nil {
		request.Releases = part.releases
		for _, id := range part.removes {
			if !slices.Contains(request.Removes, id) {
				request.Removes = append(slices.Clone(request.Removes), id)
			}
		}
	}
	for _, e := range set.entries {
		targeted := part != nil && slices.Contains(part.puts, e.id)
		if part != nil && !targeted {
			continue
		}
		if !e.complete {
			// A full set without it would remove its container. Sentinel keeps an entry that a part does not name, and it
			// refuses the set when it does not have the entry.
			request.Full = false
			continue
		}
		login, err := set.login(u, e)
		if err != nil {
			// A missing or wrong credential of one application must not keep the set of the others from going out, and
			// must not remove its running container. Only a deployment that targets it fails with the text.
			if targeted {
				return nil, err
			}
			var refusal *Refusal
			if errors.As(err, &refusal) {
				request.Full = false
				continue
			}
			return nil, err
		}
		put, err := set.put(e, login)
		if err != nil {
			return nil, err
		}
		request.Puts = append(request.Puts, put)
	}
	if request.Full {
		request.Removes = nil
	} else if part == nil {
		request.Removes = append(slices.Clone(set.removed), foreign...)
	}
	return request, nil
}

func reconcile(ctx context.Context, link nodelink.Link, node string, request *controlv1.WorkloadReconcileRequest) (*controlv1.WorkloadReconcileResult, error) {
	ctx, cancel := context.WithTimeout(ctx, sendTime)
	defer cancel()
	result, err := nodelink.Send(ctx, link, node, &controlv1.Command{
		CommandType: reconcileCapability, Payload: &controlv1.Command_WorkloadReconcile{WorkloadReconcile: request},
	})
	if err != nil {
		return nil, err
	}
	if answer := result.GetWorkloadReconcile(); answer != nil {
		return answer, nil
	}
	return nil, errors.New("Sentinel sent no result for the workload set")
}

// connected tells whether a set can go to the Node now. Another Node gets it after it connects.
func connected(node *models.Node) bool {
	supported, _ := clusternode.Supports(node, reconcileCapability)
	return node.IsUsable && node.IsReachable && supported
}

func offline(err error) bool {
	return errors.Is(err, nodelink.ErrOffline) || errors.Is(err, nodelink.ErrOutcomeUnknown)
}

func unlessOffline(err error) error {
	if offline(err) {
		return nil
	}
	return err
}

// lockNode locks the cluster before the Node, as the network does. Every transaction here takes the locks in the order cluster,
// Node, workload, operation.
func lockNode(ctx context.Context, id int64) (*models.NodeCluster, *models.Node, error) {
	cluster, err := models.Pluck[models.Node, int64](ctx, "node_cluster_id", "id", "id=$1 AND node_cluster_id IS NOT NULL", id)
	if err != nil {
		return nil, nil, err
	}
	var locked *models.NodeCluster
	if len(cluster) > 0 {
		if locked, err = models.Lock[models.NodeCluster](ctx, cluster[0]); err != nil {
			return nil, nil, err
		}
	}
	node, err := models.Lock[models.Node](ctx, id)
	if err != nil || node == nil {
		return nil, nil, err
	}
	if locked != nil && (node.NodeClusterID == nil || *node.NodeClusterID != locked.ID) {
		locked = nil
	}
	return locked, node, nil
}
