package terminalserver

import (
	"errors"
	"os"
	"sync"
	"syscall"

	"app/internal/config"
	"app/internal/nodelink"
)

// nodeClient is a shell in a container of a Node. The process that has the stream of the Node relays it.
type nodeClient struct {
	*nodelink.Terminal
	left func() // It is safe to call it more than once.
}

func (c nodeClient) Read(data []byte) (int, error) {
	read, err := c.Terminal.Read(data)
	if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		c.left()
	}
	return read, err
}

func (c nodeClient) resize(cols, rows uint16) error { return c.Terminal.Resize(cols, rows) }

func (c nodeClient) signal(syscall.Signal) {
	c.Terminal.Close()
	c.left()
}

func startNode(node, container string, onOutput func([]byte), onEnd func(reason string)) (*process, error) {
	terminal, err := nodelink.NewClient(config.Get().Nodes.Socket).Terminal(node, container, defaultCols, defaultRows)
	if err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	return run(nodeClient{terminal, sync.OnceFunc(func() { close(exited) })}, exited, false, onOutput, onEnd), nil
}
