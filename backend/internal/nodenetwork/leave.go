package nodenetwork

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	leaveTimeout    = 180 * time.Second
	pendingLeaveTTL = 300 * time.Second
)

// LeaveRequest tears down the network of a Node that left its cluster. It is stored in network_pending_leave when the
// Node was offline at the removal.
type LeaveRequest struct {
	Interface     string   `json:"interface"`
	OwnerNodeIP   *string  `json:"owner_node_ip"`
	WorkloadCIDRs []string `json:"workload_cidrs"`
}

// Map is the request as a JSON column holds it.
func (r LeaveRequest) Map() *apiwrite.Map {
	var owner any
	if r.OwnerNodeIP != nil {
		owner = *r.OwnerNodeIP
	}
	cidrs := make([]any, len(r.WorkloadCIDRs))
	for i, cidr := range r.WorkloadCIDRs {
		cidrs[i] = cidr
	}
	return apiwrite.M("interface", r.Interface, "owner_node_ip", owner, "workload_cidrs", cidrs)
}

func (r LeaveRequest) owner() string {
	if r.OwnerNodeIP == nil {
		return ""
	}
	return *r.OwnerNodeIP
}

// ParseLeave reads a network_pending_leave value. ok is false when the Node has no pending leave.
func ParseLeave(value *models.JSON) (LeaveRequest, bool) {
	if value == nil {
		return LeaveRequest{}, false
	}
	fields, ok := value.Decode().(*apiwrite.Map)
	if !ok || fields == nil {
		return LeaveRequest{}, false
	}
	req := LeaveRequest{Interface: apiwrite.String(fields.Get("interface"))}
	if owner := fields.Get("owner_node_ip"); owner != nil {
		text := apiwrite.String(owner)
		req.OwnerNodeIP = &text
	}
	if list, ok := fields.Get("workload_cidrs").([]any); ok {
		for _, item := range list {
			req.WorkloadCIDRs = append(req.WorkloadCIDRs, apiwrite.String(item))
		}
	}
	return req, true
}

// Leave removes the cluster network from a connected Node with network.cluster.leave.v1. No transaction may be open, because the
// command can take minutes. A second run changes nothing on the Node.
func Leave(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node *models.Node, req LeaveRequest) error {
	if supported, known := clusternode.Supports(node, protocol.CapabilityClusterLeave); known && !supported {
		return nodelink.ErrUnsupported
	}
	var operation *models.NodeOperation
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if operation, _, err = clusternode.CreateOperation(u.Ctx, clusternode.Operation{
			Node: node.ID, Command: protocol.CapabilityClusterLeave, Key: "node-removal:" + phpvalue.UUID(), Request: req.Map(),
		}); err != nil {
			return err
		}
		if _, err = clusternode.Transition(u, operation.ID, clusternode.Dispatched, nil); err != nil {
			return err
		}
		_, err = clusternode.Transition(u, operation.ID, clusternode.Running, nil)
		return err
	})
	if err != nil {
		return err
	}
	sending, cancel := context.WithTimeout(ctx, leaveTimeout)
	defer cancel()
	result, sendErr := nodelink.Send(sending, link, node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilityClusterLeave, CommandId: operation.UUID,
		Payload: &controlv1.Command_ClusterLeave{ClusterLeave: &controlv1.ClusterLeaveRequest{
			Interface: req.Interface, OwnerNodeIp: req.owner(), WorkloadCidrs: req.WorkloadCIDRs,
		}},
	})
	left := result.GetClusterLeave()
	if sendErr == nil && !(left.GetWireguardRemoved() && left.GetFirewallRemoved() && left.GetDiscoveryRemoved() && left.GetResolverReverted()) {
		sendErr = &nodelink.Failure{Message: "Sentinel could not remove the whole cluster network from the server."}
	}
	// The end of the operation is stored also when the user closed the page.
	saved := s.InTx(context.WithoutCancel(ctx), func(u *apiwrite.Unit) error {
		if sendErr != nil {
			_, err := clusternode.Transition(u, operation.ID, clusternode.Failed, apiwrite.M("error", clusternode.Limit(sendErr.Error(), 2000)))
			return err
		}
		if _, err := clusternode.Transition(u, operation.ID, clusternode.Verifying, nil); err != nil {
			return err
		}
		_, err := clusternode.Transition(u, operation.ID, clusternode.Succeeded, apiwrite.M("result", apiwrite.M(
			"command_id", result.GetCommandId(), "observed_at_unix_ms", result.GetObservedAtUnixMs(),
			"wireguard_removed", true, "firewall_removed", true, "discovery_removed", true, "resolver_reverted", true)))
		return err
	})
	return cmp.Or(sendErr, saved)
}

// CompletePending sends the leave of a Node that was offline when it left its cluster. It returns false while the Node
// still has a pending leave.
func CompletePending(ctx context.Context, s *apiwrite.Service, link nodelink.Link, nodeID int64) (bool, error) {
	node, err := loadNode(ctx, s, nodeID)
	if err != nil || node == nil {
		return false, err
	}
	if !clusternode.LeavePending(node) || node.NodeClusterID != nil {
		return true, nil
	}
	if !Connected(node) {
		return false, nil
	}
	cache, err := s.Cache()
	if err != nil {
		return false, err
	}
	release, locked, err := cache.Lock(ctx, fmt.Sprintf("node-network-leave:%d", node.ID), pendingLeaveTTL)
	if err != nil || !locked {
		return false, err
	}
	defer release()
	if node, err = loadNode(ctx, s, nodeID); err != nil || node == nil {
		return false, err
	}
	req, ok := ParseLeave(node.NetworkPendingLeave)
	if !ok || node.NodeClusterID != nil {
		return true, nil
	}
	if err := Leave(ctx, s, link, node, req); err != nil {
		return false, err
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, nodeID)
		if err != nil || current == nil {
			return err
		}
		return models.Update(u.Ctx, current, apiwrite.M("network_pending_leave", nil))
	})
	return err == nil, err
}

func loadNode(ctx context.Context, s *apiwrite.Service, id int64) (node *models.Node, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err = models.Find[models.Node](u.Ctx, id)
		return err
	})
	return node, err
}
