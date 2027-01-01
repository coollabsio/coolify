package nodemove

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeimage"
	"app/internal/nodescale"
	"app/internal/workload"
	"app/models"
)

// Option is a server in the dialog "Move to another server". Mismatch tells why the image does not run there.
type Option struct {
	Node     *models.Node
	Mismatch string
}

// Options is what the dialog shows for the selected servers.
type Options struct {
	Sources []*models.Node
	Targets []Option
	Group   []string // The services that share a volume with the workload and move with it.
	// Offline is the selected source when it is offline. Blocked tells why a recovery is not possible.
	Offline *models.Node
	Blocked string
	// LocalImage is true when the target copies the image from the source. ImageBlocked tells why it cannot.
	LocalImage   bool
	ImageBlocked string
}

// FindOptions lists the servers that the workload can move from and to. A source runs one replica of it. An unknown source or target
// selects the first one. Without a source or a target the result is nil.
func FindOptions(u *apiwrite.Unit, w *models.NodeWorkload, source, target string, actor clusternode.Actor) (*Options, error) {
	nodes, err := models.ListOwned[models.Node](u.Ctx, w.TeamID, "name, id",
		"node_cluster_id IN (SELECT n.node_cluster_id FROM nodes n JOIN node_workload_nodes p ON p.node_id=n.id WHERE p.node_workload_id=$2)", w.ID)
	if err != nil {
		return nil, err
	}
	selected, err := selectedNodes(u.Ctx, w.ID)
	if err != nil {
		return nil, err
	}
	options := &Options{}
	for _, node := range nodes {
		count, err := instanceCount(u.Ctx, w.ID, node.ID)
		if err != nil {
			return nil, err
		}
		if count == 1 {
			options.Sources = append(options.Sources, node)
		}
		if count > 0 || !runsWorkloads(node) || len(selected) > 0 && !slices.Contains(selected, node.ID) {
			continue
		}
		if allowed, err := clusternode.PlaceResource(u.Ctx, actor, node.ID); err != nil {
			return nil, err
		} else if allowed {
			options.Targets = append(options.Targets, Option{Node: node})
		}
	}
	if len(options.Sources) == 0 || len(options.Targets) == 0 {
		return nil, nil
	}
	revision, err := latestRevision(u.Ctx, w.ID)
	if err != nil {
		return nil, err
	}
	architectures, err := nodescale.Architectures(u.Ctx, u.Service, w, revision)
	if err != nil {
		return nil, err
	}
	for i, option := range options.Targets {
		if own := workload.Architecture(option.Node); own != "" && len(architectures) > 0 && !slices.Contains(architectures, own) {
			options.Targets[i].Mismatch = fmt.Sprintf("Server %s has the %s CPU architecture, but the image is only for %s.", option.Node.Name, own, strings.Join(architectures, ", "))
		}
	}

	from, to := options.Sources[0], options.Targets[0].Node
	if at := slices.IndexFunc(options.Sources, func(n *models.Node) bool { return n.UUID == source }); at >= 0 {
		from = options.Sources[at]
	}
	if at := slices.IndexFunc(options.Targets, func(o Option) bool { return o.Node.UUID == target }); at >= 0 {
		to = options.Targets[at].Node
	}
	group, err := workloadGroup(u.Ctx, w)
	if err != nil {
		return nil, err
	}
	options.Group = GroupNames(group)
	if IsOffline(from) {
		options.Offline = from
		members := make([]member, len(group))
		for i, item := range group {
			members[i] = member{workload: item}
		}
		if options.Blocked, err = reason(ensureRecoverable(u.Ctx, members, from)); err != nil {
			return nil, err
		}
	}
	if revision != nil && revision.Image != nil && nodeimage.Local(*revision.Image) {
		options.LocalImage = true
		options.ImageBlocked, err = moveBlockedReason(u.Ctx, from, to, revision, options.Offline != nil)
	}
	return options, err
}

// reason is the text of a refusal. Another error stays an error.
func reason(err error) (string, error) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return refusal.Message, nil
	}
	return "", err
}

// ByUUID finds the source and the target of a move that a user asks for, and checks that the user can place resources on the target.
func ByUUID(ctx context.Context, w *models.NodeWorkload, source, target string, actor clusternode.Actor) (from, to *models.Node, err error) {
	if from, err = models.FirstOwned[models.Node](ctx, w.TeamID, "", "uuid=$2 AND id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$3)", source, w.ID); err != nil {
		return nil, nil, err
	}
	if from == nil || from.NodeClusterID == nil {
		return nil, nil, refuse("This %s does not run on the selected source server.", kindLabel(w))
	}
	if to, err = models.FirstOwned[models.Node](ctx, w.TeamID, "", "uuid=$2 AND node_cluster_id=$3", target, *from.NodeClusterID); err != nil {
		return nil, nil, err
	}
	if to == nil {
		return nil, nil, refuse("Select another server in the same mesh.")
	}
	allowed, err := clusternode.PlaceResource(ctx, actor, to.ID)
	if err == nil && !allowed {
		err = &workload.Refusal{Message: "You cannot place resources on this server.", Denied: true}
	}
	return from, to, err
}
