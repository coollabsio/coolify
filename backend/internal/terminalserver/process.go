package terminalserver

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

const (
	defaultCols, defaultRows = 80, 30
	defaultPath              = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

	// Input that waits for a program that does not read. More than this ends the session.
	maxPendingInput = 8 << 20
	// The time for the last output after the process ended, when a child of it keeps the terminal open.
	lastOutputWait = 200 * time.Millisecond

	endAttempts    = 5
	detachAttempts = 3
	attemptWait    = 500 * time.Millisecond
	hangupWait     = time.Second

	// Ctrl-C first, so that a program like htop ends instead of reading the command as keys. The shell ends itself: a
	// shell in a container stays when only the connection ends (https://github.com/moby/moby/issues/9098).
	endShell = "\x03set +o history\nkill -TERM -$$ && exit\nset -o history\n"
	detach   = "\x10\x11" // Ctrl-P, Ctrl-Q
)

// client is the other side of a terminal: ssh in a pseudo-terminal, or the shell in a container of a Node.
type client interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
	resize(cols, rows uint16) error
	signal(syscall.Signal) // Each signal ends the client.
}

// process is a client that runs.
type process struct {
	client   client
	attach   bool            // The session shares the main process of the container, so it must detach and not kill.
	exited   <-chan struct{} // The client ended.
	over     chan struct{}   // Closed after the last output and before the call of onEnd.
	ended    chan struct{}   // Closed after the call of onEnd.
	stopOnce sync.Once
	wake     chan struct{} // Has room for one signal: input waits.

	mu           sync.Mutex
	input        []byte
	resumed      chan struct{} // Not nil while the page wants no output.
	reason       string
	lastActivity time.Time
}

// environment has no variable of Coolify except the token that cloudflared reads.
func environment(home string) []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = defaultPath
	}
	env := []string{"PATH=" + path, "TERM=xterm-color", "PWD=" + home}
	for _, name := range []string{"TUNNEL_SERVICE_TOKEN_ID", "TUNNEL_SERVICE_TOKEN_SECRET"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// sshClient is the terminal that ssh runs in.
type sshClient struct {
	*os.File
	command *exec.Cmd
}

func (c sshClient) resize(cols, rows uint16) error { return resize(c.File, cols, rows) }

func (c sshClient) signal(signal syscall.Signal) { syscall.Kill(-c.command.Process.Pid, signal) }

// startSSH starts the client. onOutput gets each part of the output, and onEnd the reason after the last part.
func startSSH(args []string, onOutput func([]byte), onEnd func(reason string)) (*process, error) {
	home := os.Getenv("HOME")
	command := exec.Command("ssh", args...)
	command.Dir, command.Env = home, environment(home)
	terminal, err := startPTY(command, defaultCols, defaultRows)
	if err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		command.Wait()
		terminal.SetReadDeadline(time.Now()) // Wakes readOutput, which sets the last deadline after the channel closes.
		close(exited)
	}()
	return run(sshClient{terminal, command}, exited, attachCommand.MatchString(args[len(args)-1]), onOutput, onEnd), nil
}

func run(client client, exited <-chan struct{}, attach bool, onOutput func([]byte), onEnd func(reason string)) *process {
	p := &process{
		client: client, attach: attach, exited: exited, over: make(chan struct{}), ended: make(chan struct{}),
		wake: make(chan struct{}, 1), lastActivity: time.Now(),
	}
	go p.writeInput()
	go func() {
		p.readOutput(onOutput)
		client.Close()
		<-p.exited
		close(p.over) // The page can ask for the state as soon as it knows the end.
		onEnd(p.endReason())
		close(p.ended)
	}()
	return p
}

func (p *process) readOutput(onOutput func([]byte)) {
	buffer := make([]byte, 32<<10)
	draining := false
	for {
		p.waitResumed()
		select {
		case <-p.exited:
			draining = true
			p.client.SetReadDeadline(time.Now().Add(lastOutputWait))
		default:
		}
		n, err := p.client.Read(buffer)
		if n > 0 {
			p.touch()
			onOutput(buffer[:n])
		}
		if errors.Is(err, os.ErrDeadlineExceeded) && !draining {
			continue // The process ended during the read.
		}
		if err != nil {
			// The terminal gives an error when no process has it open. ssh can close it before it ends.
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				select {
				case <-p.exited:
				case <-time.After(hangupWait):
					p.kill(syscall.SIGKILL)
				}
			}
			return
		}
	}
}

func (p *process) writeInput() {
	for {
		select {
		case <-p.ended:
			return
		case <-p.wake:
		}
		p.mu.Lock()
		data := p.input
		p.input = nil
		p.mu.Unlock()
		p.client.SetWriteDeadline(time.Time{}) // end sets one to stop a waiting write.
		if _, err := p.client.Write(data); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			return
		}
	}
}

// write adds input. It never waits for the process.
func (p *process) write(text string) (full bool) {
	p.mu.Lock()
	p.input = append(p.input, text...)
	p.lastActivity = time.Now()
	full = len(p.input) > maxPendingInput
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
	return full
}

func (p *process) touch() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastActivity = time.Now()
}

func (p *process) idle() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Since(p.lastActivity)
}

func (p *process) pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.resumed == nil {
		p.resumed = make(chan struct{})
	}
}

func (p *process) resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.resumed != nil {
		close(p.resumed)
		p.resumed = nil
	}
}

func (p *process) waitResumed() {
	p.mu.Lock()
	resumed := p.resumed
	p.mu.Unlock()
	if resumed != nil {
		select {
		case <-resumed:
		case <-p.exited:
		}
	}
}

func (p *process) endReason() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reason == "" {
		return "exited"
	}
	return p.reason
}

func (p *process) active() bool {
	select {
	case <-p.over:
		return false
	default:
		return true
	}
}

func (p *process) endsWithin(wait time.Duration) bool {
	select {
	case <-p.ended:
		return true
	case <-time.After(wait):
		return false
	}
}

func (p *process) kill(signal syscall.Signal) {
	select {
	case <-p.exited: // Another process can have the number now.
	default:
		p.client.signal(signal)
	}
}

// stop ends the process and tells whether it ended and onEnd returned. The first reason counts.
func (p *process) stop(reason string) bool {
	p.mu.Lock()
	if p.reason == "" {
		p.reason = reason
	}
	p.mu.Unlock()
	p.stopOnce.Do(p.end)
	select {
	case <-p.ended:
		return true
	default:
		return false
	}
}

func (p *process) end() {
	text, attempts := endShell, endAttempts
	if p.attach {
		text, attempts = detach, detachAttempts
	}
	// Input that the program did not read must not delay the end, and ssh cannot end while its output waits.
	p.mu.Lock()
	p.input = nil
	p.mu.Unlock()
	p.client.SetWriteDeadline(time.Now())
	p.resume()
	for range attempts {
		p.write(text)
		if p.endsWithin(attemptWait) {
			return
		}
	}
	// The end of the client makes the server hang up the session.
	p.kill(syscall.SIGHUP)
	if !p.endsWithin(hangupWait) {
		p.kill(syscall.SIGKILL)
		p.endsWithin(hangupWait)
	}
}
