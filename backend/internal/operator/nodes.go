package operator

import (
	"context"
	"errors"
	"time"
	"uuid"

	"app/internal/config"
	"app/internal/nodelink"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

func init() {
	add(Command{Name: "node:ping", Input: "{node : The UUID of the server}", Help: "Check the connection to the Sentinel of a cluster server", Offline: true, Run: pingNode})
}

func pingNode(c *Console) error {
	ctx, cancel := context.WithTimeout(c, 10*time.Second)
	defer cancel()
	started, nonce := time.Now(), uuid.New().String()
	result, err := nodelink.Send(ctx, nodelink.NewClient(config.Get().Nodes.Socket), c.Text("node"), &controlv1.Command{
		CommandType: protocol.CapabilitySystemPing, Payload: &controlv1.Command_SystemPing{SystemPing: &controlv1.SystemPingRequest{Nonce: nonce}},
	})
	if err != nil {
		return err
	}
	if result.GetSystemPing().GetNonce() != nonce {
		return errors.New("the server sent the answer of another ping")
	}
	c.Line("Sentinel " + result.GetSystemPing().GetSentinelVersion() + " answered in " + time.Since(started).Round(time.Millisecond).String())
	return nil
}
