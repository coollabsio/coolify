package nodelink

import (
	"context"
	"slices"
	"sync"

	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// call is a command that was sent on a connection. Its result stays nil when the connection ends first.
type call struct {
	done   chan struct{}
	result *controlv1.CommandResult
}

// connection is the stream of one Sentinel.
type connection struct {
	node         string
	capabilities []string
	outgoing     chan *controlv1.ControlMessage
	events       chan event
	ended        chan struct{}
	end          func() // Ends the stream. It is safe to call it more than once.

	mutex sync.Mutex
	calls map[string]*call
}

func newConnection(node string, capabilities []string) *connection {
	ended := make(chan struct{})
	return &connection{node: node, capabilities: capabilities, outgoing: make(chan *controlv1.ControlMessage, 32), events: make(chan event, 256),
		ended: ended, end: sync.OnceFunc(func() { close(ended) }), calls: map[string]*call{}}
}

// start returns the call with the ID. first is true for the caller that must send the command.
func (c *connection) start(id string) (running *call, first bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if running := c.calls[id]; running != nil {
		return running, false
	}
	running = &call{done: make(chan struct{})}
	c.calls[id] = running
	return running, true
}

// finish gives the result to all callers of the command. A nil result means that it was not sent.
func (c *connection) finish(id string, result *controlv1.CommandResult) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if running := c.calls[id]; running != nil {
		delete(c.calls, id)
		running.result = result
		close(running.done)
	}
}

func (c *connection) do(ctx context.Context, command *controlv1.Command) (*controlv1.CommandResult, error) {
	if !slices.Contains(c.capabilities, command.GetCommandType()) {
		return nil, ErrUnsupported
	}
	running, first := c.start(command.GetCommandId())
	if first {
		select {
		case c.outgoing <- &controlv1.ControlMessage{Message: &controlv1.ControlMessage_Command{Command: command}}:
		case <-c.ended:
			return nil, ErrOffline
		case <-ctx.Done():
			c.finish(command.GetCommandId(), nil)
			return nil, ErrOffline
		}
	}
	// A caller that stops waiting leaves the call, so that the next one with this ID gets the result.
	select {
	case <-running.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ended:
		select {
		case <-running.done: // The result came at the same moment.
		default:
			return nil, ErrDisconnected
		}
	}
	if running.result == nil {
		return nil, ErrOffline
	}
	return running.result, nil
}

// connections has the current connection of each Node.
type connections struct {
	mutex sync.Mutex
	nodes map[string]*connection
}

func (c *connections) get(node string) *connection {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.nodes[node]
}

// add replaces the connection of the Node. The old one is usually dead, because Sentinel opens one at a time.
func (c *connections) add(added *connection) {
	c.mutex.Lock()
	old := c.nodes[added.node]
	c.nodes[added.node] = added
	c.mutex.Unlock()
	if old != nil {
		old.end()
	}
}

func (c *connections) remove(removed *connection) {
	removed.end()
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.nodes[removed.node] == removed {
		delete(c.nodes, removed.node)
	}
}
