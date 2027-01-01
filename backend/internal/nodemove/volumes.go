package nodemove

import (
	"context"
	"errors"
	"math"
	"net"
	"strings"
	"time"

	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

type volumeService struct {
	Address string
	Port    uint32
	Used    int64 // Sum of used_bytes of the served volumes.
}

type receiveState struct {
	State      string
	BytesTotal int64
	BytesDone  int64
	Error      string
}

// serveVolumes is ServeNodeVolumes::handle(): it starts the read-only rsync service on the source.
func serveVolumes(ctx context.Context, link nodelink.Link, source *models.Node, transferID string, names []string, peerIP string, secret string, expiresAt time.Time) (*volumeService, error) {
	if err := ensureReportedCapability(source, protocol.CapabilityVolumeServe); err != nil {
		return nil, err
	}
	command := &controlv1.Command{
		CommandType: protocol.CapabilityVolumeServe,
		Payload: &controlv1.Command_VolumeServe{VolumeServe: &controlv1.VolumeServeRequest{
			TransferId: transferID, Names: names, PeerIp: peerIP, Secret: secret, ExpiresAtUnixMs: expiresAt.UnixMilli(),
		}},
	}
	// The source scans the used bytes of the volumes before it answers, so it can be slow.
	sendCtx, cancel := context.WithTimeout(ctx, volumeCommandTimeout)
	defer cancel()
	result, err := nodelink.Send(sendCtx, link, source.UUID, command)
	if err != nil {
		return nil, err
	}
	served := result.GetVolumeServe()
	invalid := func() error { return errors.New("Sentinel returned an invalid volume transfer service.") }
	if result.GetCommandId() != command.GetCommandId() || served == nil {
		return nil, invalid()
	}
	if served.GetAddress() == "" || net.ParseIP(served.GetAddress()) == nil || served.GetPort() == 0 || served.GetPort() > 65535 ||
		len(served.GetVolumes()) > 32 {
		return nil, invalid()
	}
	seen := map[string]bool{}
	var used int64
	for _, volume := range served.GetVolumes() {
		if volume == nil || volume.GetName() == "" || seen[volume.GetName()] || len(volume.GetName()) > 255 {
			return nil, invalid()
		}
		found := false
		for _, name := range names {
			if name == volume.GetName() {
				found = true
				break
			}
		}
		if !found || volume.GetUsedBytes() > math.MaxInt64 {
			return nil, invalid()
		}
		seen[volume.GetName()] = true
		used += int64(volume.GetUsedBytes())
	}
	return &volumeService{Address: served.GetAddress(), Port: served.GetPort(), Used: used}, nil
}

// stopServe is ServeNodeVolumes::stop(): it ends the service and removes its firewall rule.
func stopServe(ctx context.Context, link nodelink.Link, source *models.Node, transferID string) error {
	if err := ensureReportedCapability(source, protocol.CapabilityVolumeServe); err != nil {
		return err
	}
	command := &controlv1.Command{
		CommandType: protocol.CapabilityVolumeServe,
		Payload: &controlv1.Command_VolumeServe{VolumeServe: &controlv1.VolumeServeRequest{
			TransferId: transferID, Stop: true,
		}},
	}
	sendCtx, cancel := context.WithTimeout(ctx, volumeCommandTimeout)
	defer cancel()
	result, err := nodelink.Send(sendCtx, link, source.UUID, command)
	if err != nil {
		return err
	}
	if result.GetCommandId() != command.GetCommandId() || result.GetVolumeServe() == nil {
		return errors.New("Sentinel returned an invalid volume transfer service.")
	}
	return nil
}

// receiveVolumes is ReceiveNodeVolumes::handle(): it starts or polls one copy pass.
func receiveVolumes(ctx context.Context, link nodelink.Link, target *models.Node, transferID, pass, address string, port uint32, secret string, names []string) (receiveState, error) {
	if err := ensureReportedCapability(target, protocol.CapabilityVolumeReceive); err != nil {
		return receiveState{}, err
	}
	command := &controlv1.Command{
		CommandType: protocol.CapabilityVolumeReceive,
		Payload: &controlv1.Command_VolumeReceive{VolumeReceive: &controlv1.VolumeReceiveRequest{
			TransferId: transferID, Pass: pass, SourceAddress: address, SourcePort: port, Secret: secret, Names: names,
		}},
	}
	sendCtx, cancel := context.WithTimeout(ctx, volumeReceiveTimeout)
	defer cancel()
	result, err := nodelink.Send(sendCtx, link, target.UUID, command)
	if err != nil {
		return receiveState{}, err
	}
	state := result.GetVolumeReceive()
	if result.GetCommandId() != command.GetCommandId() || state == nil ||
		(state.GetState() != "running" && state.GetState() != "succeeded" && state.GetState() != "failed") ||
		state.GetBytesTotal() > math.MaxInt64 || state.GetBytesDone() > math.MaxInt64 || len(state.GetError()) > 4000 {
		return receiveState{}, errors.New("Sentinel returned an invalid volume copy state.")
	}
	return receiveState{
		State: state.GetState(), BytesTotal: int64(state.GetBytesTotal()), BytesDone: int64(state.GetBytesDone()),
		Error: state.GetError(),
	}, nil
}

// deleteVolumes is DeleteNodeVolumes::handle(): it deletes volumes on a Node. A missing volume is
// not an error.
func deleteVolumes(ctx context.Context, link nodelink.Link, node *models.Node, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if err := ensureReportedCapability(node, protocol.CapabilityVolumeDelete); err != nil {
		return err
	}
	command := &controlv1.Command{
		CommandType: protocol.CapabilityVolumeDelete,
		Payload:     &controlv1.Command_VolumeDelete{VolumeDelete: &controlv1.VolumeDeleteRequest{Names: names}},
	}
	sendCtx, cancel := context.WithTimeout(ctx, volumeDeleteTimeout)
	defer cancel()
	result, err := nodelink.Send(sendCtx, link, node.UUID, command)
	if err != nil {
		if strings.Contains(err.Error(), "is used by the container") {
			return refuse("Redeploy first. A container on %s still uses this volume.", node.Name)
		}
		return errors.New(limit(err.Error(), 2000))
	}
	deleted := result.GetVolumeDelete()
	if result.GetCommandId() != command.GetCommandId() || deleted == nil {
		return errors.New("Sentinel returned an invalid volume deletion result.")
	}
	if len(deleted.GetDeleted()) > 1000 || len(deleted.GetMissing()) > 1000 {
		return errors.New("Sentinel returned an invalid volume deletion result.")
	}
	for _, name := range append(append([]string{}, deleted.GetDeleted()...), deleted.GetMissing()...) {
		if len(name) > 255 {
			return errors.New("Sentinel returned an invalid volume deletion result.")
		}
	}
	return nil
}

func connectionError(err error) bool {
	return errors.Is(err, nodelink.ErrOffline) || errors.Is(err, nodelink.ErrDisconnected) ||
		errors.Is(err, nodelink.ErrOutcomeUnknown) || errors.Is(err, context.DeadlineExceeded)
}

func newTransferSecret() string {
	return phpvalue.UUID() + "-" + phpvalue.UUID()
}
