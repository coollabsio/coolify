package nodelink

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"
	"uuid"

	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// A terminal is a shell in a container of a Node (decision 0018). The terminal server connects with
// POST /nodes/<uuid>/terminals/<id>?container=…&cols=…&rows=…, and after the answer 101 the connection has the input and the output of
// the shell as they are. PUT on the same path changes the size.

const (
	terminalStart     = 15 * time.Second
	terminalKeepalive = time.Minute // Sentinel ends a session without a message for 3 minutes.
	terminalInput     = 16 << 10    // The limit of Sentinel for one message.
	// terminalOutputs is above the 256 messages that Sentinel sends without an acknowledgement.
	terminalOutputs = 1024
)

type terminal struct {
	node   string
	output chan *controlv1.TerminalOutput // Closed when nobody reads it any more.
}

// terminals are the open terminals. A terminal belongs to a Node and not to a stream, so it stays when Sentinel connects again.
type terminals struct {
	mutex sync.Mutex
	open  map[string]terminal
}

func (t *terminals) add(id, node string) (<-chan *controlv1.TerminalOutput, bool) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if _, used := t.open[id]; used {
		return nil, false
	}
	if t.open == nil {
		t.open = map[string]terminal{}
	}
	added := terminal{node, make(chan *controlv1.TerminalOutput, terminalOutputs)}
	t.open[id] = added
	return added.output, true
}

func (t *terminals) remove(id string) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if found, ok := t.open[id]; ok {
		delete(t.open, id)
		close(found.output)
	}
}

// deliver never waits, because it runs in the reader of the stream. A Node cannot write to the terminal of another Node.
func (t *terminals) deliver(node string, output *controlv1.TerminalOutput) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	found, ok := t.open[output.GetSessionId()]
	if !ok || found.node != node {
		return
	}
	select {
	case found.output <- output:
	default: // Sentinel does not wait for the acknowledgements.
		delete(t.open, output.GetSessionId())
		close(found.output)
	}
}

func (t *terminals) of(id, node string) bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	found, ok := t.open[id]
	return ok && found.node == node
}

// tell sends a message to the shell. Without a stream the message is lost.
func (s *Server) tell(node string, input *controlv1.TerminalInput) {
	c := s.connections.get(node)
	if c == nil {
		return
	}
	select {
	case c.outgoing <- &controlv1.ControlMessage{Message: &controlv1.ControlMessage_TerminalInput{TerminalInput: input}}:
	case <-c.ended:
	}
}

func terminalSize(r *http.Request) *controlv1.TerminalSize {
	cols, _ := strconv.ParseUint(r.URL.Query().Get("cols"), 10, 16)
	rows, _ := strconv.ParseUint(r.URL.Query().Get("rows"), 10, 16)
	return &controlv1.TerminalSize{Cols: uint32(cols), Rows: uint32(rows)}
}

func (s *Server) answerTerminal(w http.ResponseWriter, r *http.Request) {
	node, id, size := r.PathValue("node"), r.PathValue("id"), terminalSize(r)
	// The first output can come before the result of the command.
	output, added := s.terminals.add(id, node)
	if !added {
		http.Error(w, "the terminal is already open", http.StatusConflict)
		return
	}
	defer s.terminals.remove(id)
	// Also after an error, because Sentinel can have opened the shell.
	defer s.tell(node, &controlv1.TerminalInput{SessionId: id, Frame: &controlv1.TerminalInput_Close{Close: true}})
	ctx, cancel := context.WithTimeout(r.Context(), terminalStart)
	_, err := Send(ctx, s, node, &controlv1.Command{
		CommandType: protocol.CapabilityWorkloadTerminal,
		Payload: &controlv1.Command_WorkloadTerminal{WorkloadTerminal: &controlv1.WorkloadTerminalRequest{
			SessionId: id, Container: r.URL.Query().Get("container"), Cols: size.Cols, Rows: size.Rows,
		}},
	})
	cancel()
	if err != nil {
		refuse(w, err)
		return
	}
	connection, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer connection.Close()
	defer context.AfterFunc(s.stopping, func() { connection.Close() })()
	if _, err := io.WriteString(connection, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: terminal\r\n\r\n"); err != nil {
		return
	}
	left := make(chan struct{})
	go func() {
		defer s.terminals.remove(id) // Ends the loop below.
		defer close(left)
		data := make([]byte, terminalInput)
		for {
			read, err := buffered.Read(data)
			if read > 0 {
				s.tell(node, &controlv1.TerminalInput{SessionId: id, Frame: &controlv1.TerminalInput_Stdin{Stdin: slices.Clone(data[:read])}})
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { // A page that does not read its output keeps its shell.
		ticker := time.NewTicker(terminalKeepalive)
		defer ticker.Stop()
		for {
			select {
			case <-left:
				return
			case <-ticker.C:
				s.tell(node, &controlv1.TerminalInput{SessionId: id, Frame: &controlv1.TerminalInput_Keepalive{Keepalive: true}})
			}
		}
	}()
	for message := range output {
		data := message.GetStdout()
		if message.GetExit() != nil {
			return
		}
		// A slow page delays the acknowledgement, and Sentinel then stops reading the output of the shell.
		if _, err := connection.Write(data); err != nil {
			return
		}
		s.tell(node, &controlv1.TerminalInput{SessionId: id, Frame: &controlv1.TerminalInput_Ack{Ack: uint32(len(data))}})
	}
}

func (s *Server) resizeTerminal(w http.ResponseWriter, r *http.Request) {
	node, id := r.PathValue("node"), r.PathValue("id")
	if !s.terminals.of(id, node) {
		http.Error(w, "the terminal is not open", http.StatusNotFound)
		return
	}
	s.tell(node, &controlv1.TerminalInput{SessionId: id, Frame: &controlv1.TerminalInput_Resize{Resize: terminalSize(r)}})
	w.WriteHeader(http.StatusNoContent)
}

// Terminal is the connection to a shell in a container of a Node. The shell ends when it closes.
type Terminal struct {
	net.Conn
	reader  *bufio.Reader
	client  *Client
	address string
}

func (t *Terminal) Read(data []byte) (int, error) { return t.reader.Read(data) }

func (t *Terminal) Resize(cols, rows uint16) error {
	request, err := http.NewRequest(http.MethodPut, t.address+"?"+dimensions(cols, rows).Encode(), nil)
	if err != nil {
		return err
	}
	response, err := t.client.http.Do(request)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

func dimensions(cols, rows uint16) url.Values {
	return url.Values{"cols": {strconv.Itoa(int(cols))}, "rows": {strconv.Itoa(int(rows))}}
}

// Terminal starts a shell. The caller checked that the user may use the container.
func (c *Client) Terminal(node, container string, cols, rows uint16) (*Terminal, error) {
	query := dimensions(cols, rows)
	query.Set("container", container)
	address := "http://coolify/nodes/" + url.PathEscape(node) + "/terminals/" + uuid.New().String()
	request, err := http.NewRequest(http.MethodPost, address+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	connection, err := net.DialTimeout("unix", c.socket, 5*time.Second)
	if err != nil {
		return nil, ErrOffline // The server restarts.
	}
	reader := bufio.NewReader(connection)
	connection.SetDeadline(time.Now().Add(terminalStart + 5*time.Second))
	err = request.Write(connection)
	var response *http.Response
	if err == nil {
		response, err = http.ReadResponse(reader, request)
	}
	if err != nil {
		connection.Close()
		return nil, ErrDisconnected
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		defer connection.Close()
		return nil, refusal(response)
	}
	connection.SetDeadline(time.Time{})
	return &Terminal{connection, reader, c, address}, nil
}

// refusal is the error of an answer that is no success.
func refusal(response *http.Response) error {
	if known := statuses[response.StatusCode]; known != nil {
		return known
	}
	text, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	return errors.New(string(text))
}
