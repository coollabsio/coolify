// Package nodeimage has the images that stay in the Podman store of the Nodes (decision 0030). A build without an external registry is
// such an image. A Node that must run it, and did not build it, copies it from another Node of the cluster.
package nodeimage

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"uuid"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"go.laravel.com/str"
)

const (
	prefix = "localhost/"

	// MaxCopy limits one Copy, so that a deployment ends before RecoverStale stops it.
	MaxCopy   = 10 * time.Minute
	pollTime  = 2 * time.Second
	serveTime = 30 * time.Minute // For a source that never gets the stop.
)

// Local tells whether an image exists only on the Nodes that built or copied it.
func Local(image string) bool { return strings.HasPrefix(image, prefix) }

// Name is the image of a build.
func Name(workload, build string) string { return prefix + workload + ":" + build }

// Error is a reason for the user.
type Error string

func (e Error) Error() string { return string(e) }

// Copy brings the local image of a workload to the Node. It does nothing for an image from a registry, and when the Node has the image.
// Call it without an open transaction. A reason for the user is an Error.
func Copy(ctx context.Context, s *apiwrite.Service, link nodelink.Link, target *models.Node, workload int64, image string) error {
	if !Local(image) {
		return nil
	}
	var sources []*models.Node
	var has, had bool
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		has, had, sources, err = find(u.Ctx, target, workload, image)
		return err
	})
	if err != nil || has || had && len(sources) == 0 {
		return err // Without another source, Podman tells when the image is gone.
	}
	if supported, _ := clusternode.Supports(target, protocol.CapabilityImageFetch); !supported || phpvalue.OrEmpty(target.WireGuardIP) == "" {
		return Error("The image is not on server " + target.Name + ", and this server cannot copy it from another one. Upgrade Sentinel there, or deploy the application again.")
	}
	ctx, cancel := context.WithTimeout(ctx, MaxCopy)
	defer cancel()
	var reasons []string
	for _, source := range sources {
		err := transfer(ctx, link, source, target, image)
		if err == nil {
			return nil
		}
		if context.Cause(ctx) == context.Canceled {
			return ctx.Err()
		}
		reasons = append(reasons, source.Name+": "+clusternode.Limit(err.Error(), 500))
	}
	reason := "No online server of the cluster has it."
	if len(reasons) > 0 {
		reason = "Copies failed: " + strings.Join(reasons, " ")
	}
	return Error(fmt.Sprintf("The image is not on server %s. %s Deploy the application again to build it.", target.Name, reason))
}

// find tells whether a container on the Node keeps the image there, whether the Node had it before, and which other Nodes can give it:
// the one that built it, then the ones that ran it.
func find(ctx context.Context, target *models.Node, workload int64, image string) (has, had bool, sources []*models.Node, err error) {
	if target.NodeClusterID == nil {
		return false, true, nil, nil
	}
	const revisions = "(SELECT id FROM node_workload_revisions WHERE node_workload_id=$1 AND image=$2)"
	if has, err = models.Exists[models.NodeContainer](ctx, "node_id=$3 AND node_workload_revision_id IN "+revisions, workload, image, target.ID); err != nil || has {
		return has, true, nil, err
	}
	builders, err := models.Pluck[models.NodeBuild, *int64](ctx, "node_id", "id DESC", "node_workload_id=$1 AND image=$2 AND status='succeeded'", workload, image)
	if err != nil {
		return false, false, nil, err
	}
	runners, err := models.Pluck[models.NodeOperation, int64](ctx, "node_id", "id DESC",
		"command_type='workload.deploy.v1' AND status='succeeded' AND node_workload_revision_id IN "+revisions, workload, image)
	if err != nil {
		return false, false, nil, err
	}
	var ids []int64
	for _, id := range builders {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	nodes, err := models.ListOwned[models.Node](ctx, target.TeamID, "id", "node_cluster_id=$2", *target.NodeClusterID)
	if err != nil {
		return false, false, nil, err
	}
	seen := map[int64]bool{}
	for _, id := range append(ids, runners...) {
		if id == target.ID {
			had = true
		}
		at := slices.IndexFunc(nodes, func(node *models.Node) bool { return node.ID == id })
		if seen[id] || at < 0 || id == target.ID || !nodenetwork.Connected(nodes[at]) {
			continue
		}
		seen[id] = true
		if supported, _ := clusternode.Supports(nodes[at], protocol.CapabilityImageServe); supported {
			sources = append(sources, nodes[at])
		}
	}
	return false, had, sources, nil
}

// transfer lets the source serve the image in the private network of the cluster to the target only, and waits until the target has it.
func transfer(ctx context.Context, link nodelink.Link, source, target *models.Node, image string) error {
	id, secret := uuid.New().String(), str.Random(64)
	hide := func(err error) error {
		if err == nil {
			return nil
		}
		return errors.New(strings.ReplaceAll(err.Error(), secret, "[hidden]"))
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if _, err := serve(ctx, link, source, &controlv1.ImageServeRequest{TransferId: id, Stop: true}); err != nil {
			log.Printf("nodeimage: server %d did not confirm the end of a copy: %v", source.ID, hide(err))
		}
	}()
	served, err := serve(ctx, link, source, &controlv1.ImageServeRequest{
		TransferId: id, Image: image, PeerIp: *target.WireGuardIP, Secret: secret, ExpiresAtUnixMs: time.Now().Add(serveTime).UnixMilli(),
	})
	if err != nil {
		return hide(err)
	}
	request := &controlv1.ImageFetchRequest{
		TransferId: id, SourceAddress: served.GetAddress(), SourcePort: served.GetPort(), Secret: secret,
		Repository: served.GetRepository(), Digest: served.GetDigest(), Image: image, ImageId: served.GetImageId(),
	}
	for {
		result, err := send(ctx, link, target, &controlv1.Command{CommandType: protocol.CapabilityImageFetch, Payload: &controlv1.Command_ImageFetch{ImageFetch: request}}, time.Minute)
		switch fetched := result.GetImageFetch(); {
		case errors.Is(err, nodelink.ErrOutcomeUnknown) && ctx.Err() == nil: // The same transfer gives its state again.
		case err != nil:
			return hide(err)
		case fetched.GetState() == "succeeded" && fetched.GetImageId() == served.GetImageId():
			return nil
		case fetched.GetState() == "failed" && fetched.GetError() != "":
			return hide(errors.New(fetched.GetError()))
		case fetched.GetState() != "running":
			return errors.New("the server sent a wrong state of the copy")
		}
		if err := phpvalue.Sleep(ctx, pollTime); err != nil {
			return errors.New("the copy did not finish in time")
		}
	}
}

func serve(ctx context.Context, link nodelink.Link, source *models.Node, request *controlv1.ImageServeRequest) (*controlv1.ImageServeResult, error) {
	result, err := send(ctx, link, source, &controlv1.Command{CommandType: protocol.CapabilityImageServe, Payload: &controlv1.Command_ImageServe{ImageServe: request}}, MaxCopy)
	if err != nil {
		return nil, err
	}
	served := result.GetImageServe()
	if served == nil || !request.Stop && (served.GetAddress() != phpvalue.OrEmpty(source.WireGuardIP) || served.GetPort() == 0 || served.GetDigest() == "" || served.GetImageId() == "") {
		return nil, errors.New("the server did not offer the image")
	}
	return served, nil
}

func send(ctx context.Context, link nodelink.Link, node *models.Node, command *controlv1.Command, limit time.Duration) (*controlv1.CommandResult, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return nodelink.Send(ctx, link, node.UUID, command)
}
