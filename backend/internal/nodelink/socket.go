package nodelink

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"google.golang.org/protobuf/proto"
)

// POST /nodes/<uuid>/commands has a Command as Protobuf. The answer is 200 with the CommandResult, or another status with an error of
// this package. PUT /nodes/<uuid>/files/<id> has the path of a file for Offer. terminals.go has the
// terminals. The mode of the socket is the only access check.

// statuses are the errors that a Client gives to its caller again.
var statuses = map[int]error{
	http.StatusServiceUnavailable: ErrOffline, http.StatusBadGateway: ErrDisconnected, http.StatusNotImplemented: ErrUnsupported,
}

func listenSocket(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// A killed server leaves its socket. A server that still answers keeps it.
	if running, err := net.DialTimeout("unix", path, time.Second); err == nil {
		running.Close()
		return nil, errors.New("another server uses the socket " + path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

func (s *Server) serveSocket(ctx context.Context, listener net.Listener) error {
	routes := http.NewServeMux()
	routes.HandleFunc("POST /nodes/{node}/commands", s.answer)
	routes.HandleFunc("PUT /nodes/{node}/files/{id}", s.answerOffer)
	routes.HandleFunc("POST /nodes/{node}/terminals/{id}", s.answerTerminal)
	routes.HandleFunc("PUT /nodes/{node}/terminals/{id}", s.resizeTerminal)
	server := &http.Server{Handler: routes, ReadHeaderTimeout: 5 * time.Second}
	// The callers send their commands again after the restart, so they do not wait for the running ones.
	defer context.AfterFunc(ctx, func() { server.Close() })()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxMessageBytes))
	command := &controlv1.Command{}
	if err != nil || proto.Unmarshal(body, command) != nil || command.GetCommandId() == "" {
		http.Error(w, "invalid command", http.StatusBadRequest)
		return
	}
	result, err := s.Do(r.Context(), r.PathValue("node"), command)
	if err == nil {
		body, err = proto.Marshal(result)
	}
	if err == nil {
		w.Header().Set("Content-Type", "application/protobuf")
		_, _ = w.Write(body)
		return
	}
	refuse(w, err)
}

// refuse answers with an error of this package, so that the Client can give it to its caller.
func refuse(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	for status, known := range statuses {
		if errors.Is(err, known) {
			code = status
		}
	}
	http.Error(w, err.Error(), code)
}

// Client is the Link of the programs that do not have the streams.
type Client struct {
	http   *http.Client
	socket string
}

func NewClient(socket string) *Client {
	return &Client{socket: socket, http: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
	}}}}
}

func (c *Client) Do(ctx context.Context, node string, command *controlv1.Command) (*controlv1.CommandResult, error) {
	body, err := proto.Marshal(command)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://coolify/nodes/"+url.PathEscape(node)+"/commands", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		if failed := (*net.OpError)(nil); errors.As(err, &failed) && failed.Op == "dial" {
			return nil, ErrOffline // The server restarts.
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrDisconnected
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrDisconnected
	}
	if known := statuses[response.StatusCode]; known != nil {
		return nil, known
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the Coolify server refused the command: %s", bytes.TrimSpace(answer))
	}
	result := &controlv1.CommandResult{}
	if err := proto.Unmarshal(answer, result); err != nil {
		return nil, errors.New("the Coolify server sent an invalid result")
	}
	return result, nil
}
