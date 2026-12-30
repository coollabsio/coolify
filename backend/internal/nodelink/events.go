package nodelink

import (
	"context"
	"log"

	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// Set names the desired workload set that a Sentinel stores. It is zero without one.
type Set struct {
	Generation uint64
	Hash       string
}

// Events are the messages of Sentinel that other packages handle. The functions run in the order of the messages, one at a time for
// each connection, and must be short.
type Events struct {
	// Connected and Heartbeat get the set that Sentinel has now.
	Connected, Heartbeat func(ctx context.Context, node string, set Set) error
	// Status stores a status of a workload. Sentinel sends it again until this returns nil, so it can come more than once.
	Status func(ctx context.Context, node string, status *controlv1.WorkloadStatus) error
	// RuntimeChanged means that a container started, stopped or crashed.
	RuntimeChanged func(ctx context.Context, node string) error
}

// event has one of its fields, or the set of a heartbeat.
type event struct {
	connected, runtime bool
	status             *controlv1.WorkloadStatus
	set                Set
}

// tell never waits, because the reader must stay free for command results. Each lost event comes again: Sentinel repeats a status
// without an EventAck, and the next heartbeat has the set.
func (c *connection) tell(e event) {
	select {
	case c.events <- e:
	default:
		log.Printf("WARN  nodes: %s sends events faster than Coolify stores them", c.node)
	}
}

func (s *Server) handleEvents(c *connection) {
	for {
		select {
		case <-c.ended:
			return
		case e := <-c.events:
			if err := s.handleEvent(c, e); err != nil {
				log.Printf("ERROR  nodes: cannot store an event of %s: %v", c.node, err)
			}
		}
	}
}

func (s *Server) handleEvent(c *connection, e event) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.stopping), databaseTime)
	defer cancel()
	switch {
	case e.status != nil:
		if err := s.events.Status(ctx, c.node, e.status); err != nil {
			return err
		}
		select {
		case c.outgoing <- &controlv1.ControlMessage{Message: &controlv1.ControlMessage_EventAck{EventAck: &controlv1.EventAck{EventId: e.status.GetEventId()}}}:
		case <-c.ended:
		}
		return nil
	case e.runtime:
		return s.events.RuntimeChanged(ctx, c.node)
	case e.connected:
		return s.events.Connected(ctx, c.node, e.set)
	}
	return s.events.Heartbeat(ctx, c.node, e.set)
}
