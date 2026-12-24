package storageprobe

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	packetInit      = 1
	packetVersion   = 2
	packetOpen      = 3
	packetClose     = 4
	packetRead      = 5
	packetWrite     = 6
	packetOpenDir   = 11
	packetReadDir   = 12
	packetRemove    = 13
	packetMakeDir   = 14
	packetRemoveDir = 15
	packetStat      = 17
	packetStatus    = 101
	packetHandle    = 102
	packetData      = 103
	packetName      = 104
	packetAttrs     = 105
	statusEOF       = 1
	statusNotFound  = 2
	maxPacketBytes  = 1 << 20
	readBytes       = 32 << 10
	readsInFlight   = 32
	stallTime       = time.Minute
	hostKeyAlias    = "sftp-storage"
	attrSize        = 0x01
	attrOwner       = 0x02
	attrPermissions = 0x04
)

var statusNames = []string{"SSH_FX_OK", "SSH_FX_EOF", "SSH_FX_NO_SUCH_FILE", "SSH_FX_PERMISSION_DENIED", "SSH_FX_FAILURE", "SSH_FX_BAD_MESSAGE",
	"SSH_FX_NO_CONNECTION", "SSH_FX_CONNECTION_LOST", "SSH_FX_OP_UNSUPPORTED"}

// requestFailed is SftpRequestFailed: the server refused a request.
type requestFailed struct {
	status  uint32
	message string
}

func (e *requestFailed) Error() string { return e.message }

// sftpConnection is App\Support\SftpConnection. It speaks SFTP version 3 through the OpenSSH client, which negotiates
// a post-quantum key exchange when the server has one.
type sftpConnection struct {
	ctx           context.Context
	host, address string
	port          int
	storage       Storage

	directory string
	process   *exec.Cmd
	input     io.WriteCloser
	output    chan []byte
	exited    chan struct{}
	buffer    []byte
	requests  uint32
	// pending has the requests without a reply. A reply to one that is false is dropped.
	pending map[uint32]bool
	early   map[uint32]packet
	// presented is the host key that the server showed.
	presented string
}

func (c *sftpConnection) command() []string {
	type option struct{ name, value string }
	check := "accept-new"
	if c.storage.HostKey != "" {
		check = "yes"
	}
	options := []option{
		{"UserKnownHostsFile", c.directory + "/known_hosts"}, {"GlobalKnownHostsFile", "/dev/null"}, {"HostKeyAlias", hostKeyAlias},
		{"StrictHostKeyChecking", check}, {"UpdateHostKeys", "no"}, {"HashKnownHosts", "no"}, {"CheckHostIP", "no"}, {"ConnectTimeout", "15"},
		{"ServerAliveInterval", "15"}, {"ServerAliveCountMax", "4"}, {"ClearAllForwardings", "yes"}, {"ForwardAgent", "no"}, {"ForwardX11", "no"},
		{"ControlMaster", "no"}, {"ControlPath", "none"}, {"IdentityAgent", "none"},
		// ERROR hides why a key exchange failed. connectionLost drops the INFO notes.
		{"LogLevel", "INFO"},
	}
	if c.storage.HostKey != "" {
		// Ask for the type of the saved key, else a server with several keys can present another one.
		algorithms, _, _ := strings.Cut(c.storage.HostKey, " ")
		if algorithms == "ssh-rsa" {
			algorithms = "rsa-sha2-512,rsa-sha2-256,ssh-rsa"
		}
		options = append(options, option{"HostKeyAlgorithms", algorithms})
	}
	if c.storage.PrivateKey != "" {
		options = append(options, option{"BatchMode", "yes"}, option{"PreferredAuthentications", "publickey"}, option{"IdentitiesOnly", "yes"}, option{"IdentityFile", c.directory + "/identity"})
	} else {
		options = append(options, option{"BatchMode", "no"}, option{"PreferredAuthentications", "password,keyboard-interactive"}, option{"PubkeyAuthentication", "no"}, option{"NumberOfPasswordPrompts", "1"})
	}
	arguments := []string{"-F", "/dev/null"}
	for _, o := range options {
		arguments = append(arguments, "-o", o.name+"="+o.value)
	}
	return append(arguments, "-p", strconv.Itoa(c.port), "-l", c.storage.Key, "-s", "--", c.address, "sftp")
}

var knownHostKey = regexp.MustCompile(`(?i)^[a-z0-9@.-]+ [A-Za-z0-9+/]+={0,2}$`)

func (c *sftpConnection) connect() error {
	if c.process != nil {
		return nil
	}
	if c.storage.HostKey != "" && !knownHostKey.MatchString(c.storage.HostKey) {
		return &connectionFailed{"The saved SFTP host key is not valid. Reset it in the storage settings."}
	}
	directory, err := os.MkdirTemp("", "coolify-sftp-")
	if err != nil {
		return &connectionFailed{"Coolify could not create a temporary directory for the SFTP connection."}
	}
	c.directory = directory
	files := map[string]string{}
	if c.storage.HostKey != "" {
		files["known_hosts"] = hostKeyAlias + " " + c.storage.HostKey + "\n"
	}
	environment := []string{"PATH=" + cmp.Or(os.Getenv("PATH"), "/usr/local/bin:/usr/bin:/bin"), "HOME=" + cmp.Or(os.Getenv("HOME"), directory)}
	if c.storage.PrivateKey != "" {
		files["identity"] = strings.TrimRight(strings.ReplaceAll(c.storage.PrivateKey, "\r\n", "\n"), " \t\n\r\x00\v") + "\n"
	} else {
		// ssh reads the password from this program. The password stays in the environment of the process.
		files["askpass"] = "#!/bin/sh\nprintf '%s\\n' \"$COOLIFY_SFTP_PASSWORD\"\n"
		environment = append(environment, "SSH_ASKPASS="+directory+"/askpass", "SSH_ASKPASS_REQUIRE=force", "COOLIFY_SFTP_PASSWORD="+c.storage.Secret)
	}
	for name, content := range files {
		mode := os.FileMode(0o600)
		if name == "askpass" {
			mode = 0o700
		}
		if os.WriteFile(filepath.Join(directory, name), []byte(content), mode) != nil {
			c.disconnect()
			return &connectionFailed{"Coolify could not write a temporary file for the SFTP connection."}
		}
	}
	if err := c.start(environment); err != nil {
		c.disconnect()
		return &connectionFailed{"Coolify could not start the ssh client."}
	}
	if err := c.handshake(); err != nil {
		c.disconnect()
		return err
	}
	if c.presented = c.storage.HostKey; c.presented == "" {
		known, _ := os.ReadFile(filepath.Join(directory, "known_hosts"))
		if fields := strings.Fields(string(known)); len(fields) >= 3 {
			c.presented = fields[1] + " " + fields[2]
		}
	}
	// ssh is logged in, so it does not need the key or the password program anymore.
	_ = os.Remove(filepath.Join(directory, "identity"))
	_ = os.Remove(filepath.Join(directory, "askpass"))
	return nil
}

func (c *sftpConnection) start(environment []string) error {
	stderr, err := os.OpenFile(filepath.Join(c.directory, "stderr"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer stderr.Close()
	process := exec.CommandContext(c.ctx, "ssh", c.command()...)
	process.Dir, process.Env, process.Stderr = c.directory, environment, stderr
	input, err := process.StdinPipe()
	if err != nil {
		return err
	}
	output, err := process.StdoutPipe()
	if err != nil {
		return err
	}
	if err := process.Start(); err != nil {
		return err
	}
	c.process, c.input, c.output, c.exited = process, input, make(chan []byte), make(chan struct{})
	go func(chunks chan<- []byte, exited chan<- struct{}) {
		defer close(exited)
		for {
			chunk := make([]byte, 64<<10)
			n, err := output.Read(chunk)
			if n > 0 {
				select {
				case chunks <- chunk[:n]:
				case <-c.ctx.Done():
				}
			}
			if err != nil {
				break
			}
		}
		close(chunks)
		_ = process.Wait()
	}(c.output, c.exited)
	return nil
}

func (c *sftpConnection) handshake() error {
	if err := c.send([]byte{0, 0, 0, 5, packetInit, 0, 0, 0, 3}); err != nil {
		return err
	}
	kind, payload, err := c.packet()
	switch {
	case err != nil:
		return err
	case kind != packetVersion:
		return &connectionFailed{"The server did not start the SFTP subsystem."}
	case len(payload) < 4 || binary.BigEndian.Uint32(payload) != 3:
		return &connectionFailed{"The SFTP server does not support SFTP version 3."}
	}
	return nil
}

func (c *sftpConnection) disconnect() {
	if c.process != nil {
		_ = c.input.Close()
		// ssh ends when its input closes. A server that does not answer anymore must not block Coolify.
		deadline := time.After(2 * time.Second)
		for open := true; open; {
			select {
			case _, more := <-c.output:
				if !more {
					c.output = nil
				}
			case <-c.exited:
				open = false
			case <-deadline:
				_ = c.process.Process.Kill()
				open = false
			}
		}
		c.process, c.buffer, c.pending, c.early = nil, nil, nil, nil
	}
	if c.directory != "" {
		_ = os.RemoveAll(c.directory)
		c.directory = ""
	}
}

func (c *sftpConnection) send(data []byte) error {
	if _, err := c.input.Write(data); err != nil {
		return c.connectionLost("The SFTP connection closed.")
	}
	return nil
}

func (c *sftpConnection) read(size int) ([]byte, error) {
	stall := time.NewTimer(stallTime)
	defer stall.Stop()
	for len(c.buffer) < size {
		select {
		case chunk, ok := <-c.output:
			if !ok {
				return nil, c.connectionLost("The SFTP connection closed.")
			}
			c.buffer = append(c.buffer, chunk...)
			stall.Reset(stallTime)
		case <-stall.C:
			return nil, c.connectionLost("The SFTP server did not answer within 60 seconds.")
		case <-c.ctx.Done():
			return nil, c.ctx.Err()
		}
	}
	data := c.buffer[:size]
	c.buffer = c.buffer[size:]
	return data, nil
}

func (c *sftpConnection) packet() (byte, []byte, error) {
	header, err := c.read(4)
	if err != nil {
		return 0, nil, err
	}
	length := binary.BigEndian.Uint32(header)
	if length < 1 || length > maxPacketBytes {
		c.disconnect()
		return 0, nil, &connectionFailed{"The SFTP server sent a packet with an invalid length."}
	}
	packet, err := c.read(int(length))
	if err != nil {
		return 0, nil, err
	}
	return packet[0], packet[1:], nil
}

// connectionLost is the error of ssh (refused, timed out, permission denied, host key) when it wrote one.
func (c *sftpConnection) connectionLost(fallback string) error {
	stderr := filepath.Join(c.directory, "stderr")
	select {
	case <-c.exited:
	case <-time.After(2 * time.Second):
	}
	output, _ := os.ReadFile(stderr)
	var lines []string
	for line := range strings.SplitSeq(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n") {
		if line != "" && !strings.HasPrefix(line, "Warning: Permanently added") && !strings.HasPrefix(line, "** ") {
			lines = append(lines, line)
		}
	}
	message := strings.Trim(strings.Join(lines, "\n"), " \t\n\r\x00\v")
	c.disconnect()
	if c.storage.HostKey != "" && (strings.Contains(message, "Host key verification failed") || strings.Contains(message, "no matching host key type found")) {
		return &hostKeyChanged{c.host}
	}
	return &connectionFailed{cmp.Or(message, fallback)}
}

func text(value string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(value))), value...)
}

type packet struct {
	kind byte
	body []byte
}

// call sends one request and waits for its reply.
func (c *sftpConnection) call(kind byte, fields ...[]byte) (byte, []byte, error) {
	id, err := c.request(kind, fields...)
	if err != nil {
		return 0, nil, err
	}
	return c.reply(id)
}

func (c *sftpConnection) request(kind byte, fields ...[]byte) (uint32, error) {
	if err := c.connect(); err != nil {
		return 0, err
	}
	payload := bytes.Join(fields, nil)
	id := c.requests
	c.requests++
	head := append(binary.BigEndian.AppendUint32(nil, uint32(len(payload)+5)), kind)
	if err := c.send(append(binary.BigEndian.AppendUint32(head, id), payload...)); err != nil {
		return 0, err
	}
	if c.pending == nil {
		c.pending, c.early = map[uint32]bool{}, map[uint32]packet{}
	}
	c.pending[id] = true
	return id, nil
}

// reply waits for the reply to one request, and keeps the replies to the other ones.
func (c *sftpConnection) reply(id uint32) (byte, []byte, error) {
	for {
		if found, ok := c.early[id]; ok {
			delete(c.early, id)
			return found.kind, found.body, nil
		}
		kind, body, err := c.packet()
		if err != nil {
			return 0, nil, err
		}
		if len(body) < 4 {
			c.disconnect()
			return 0, nil, &connectionFailed{"The SFTP server sent a reply without a request ID."}
		}
		of := binary.BigEndian.Uint32(body)
		wanted, sent := c.pending[of]
		if !sent {
			c.disconnect()
			return 0, nil, &connectionFailed{"The SFTP server sent a reply to a request that Coolify did not send."}
		}
		delete(c.pending, of)
		if wanted {
			c.early[of] = packet{kind, body[4:]}
		}
	}
}

var errShortPacket = &connectionFailed{"The SFTP server sent a packet that is too short."}

func takeUint(data []byte) (uint32, []byte, error) {
	if len(data) < 4 {
		return 0, nil, errShortPacket
	}
	return binary.BigEndian.Uint32(data), data[4:], nil
}

func takeText(data []byte) (string, []byte, error) {
	size, rest, err := takeUint(data)
	if err != nil || uint64(size) > uint64(len(rest)) {
		return "", nil, errShortPacket
	}
	return string(rest[:size]), rest[size:], nil
}

// expect returns the error of a status reply, unless the reply has the expected type.
func expect(kind byte, reply []byte, expected byte) error {
	if kind == expected && kind != packetStatus {
		return nil
	}
	if kind != packetStatus {
		return &connectionFailed{fmt.Sprintf("The SFTP server sent an unexpected reply (type %d).", kind)}
	}
	code, rest, err := takeUint(reply)
	if err != nil {
		return err
	}
	if expected == packetStatus && code == 0 {
		return nil
	}
	name := fmt.Sprintf("SSH_FX_%d", code)
	if int(code) < len(statusNames) {
		name = statusNames[code]
	}
	if len(rest) >= 4 {
		message, _, err := takeText(rest)
		if err != nil {
			return err
		}
		if message != "" {
			name += ": " + message
		}
	}
	return &requestFailed{code, name}
}

func (c *sftpConnection) status(kind byte, fields ...[]byte) error {
	kind, reply, err := c.call(kind, fields...)
	if err != nil {
		return err
	}
	return expect(kind, reply, packetStatus)
}

func (c *sftpConnection) handle(kind byte, fields ...[]byte) (string, error) {
	kind, reply, err := c.call(kind, fields...)
	if err != nil {
		return "", err
	}
	if err := expect(kind, reply, packetHandle); err != nil {
		return "", err
	}
	handle, _, err := takeText(reply)
	return handle, err
}

// list reads every page of a directory, as a restore does.
func (c *sftpConnection) list(directory string) error {
	handle, err := c.handle(packetOpenDir, text(directory))
	if err != nil {
		return err
	}
	for {
		kind, reply, err := c.call(packetReadDir, text(handle))
		if err != nil {
			return err
		}
		if code, _, err := takeUint(reply); kind == packetStatus && err == nil && code == statusEOF {
			break
		}
		if err := expect(kind, reply, packetName); err != nil {
			_ = c.closeHandle(handle)
			return err
		}
	}
	return c.closeHandle(handle)
}

// closeHandle ignores a refusal: the directory is read, so it changes nothing for the caller.
func (c *sftpConnection) closeHandle(handle string) error {
	err := c.status(packetClose, text(handle))
	if _, refused := errors.AsType[*requestFailed](err); refused {
		return nil
	}
	return err
}

// stat returns the type of the entry, or "" when it does not exist, and its size, or -1 when the server leaves it out.
func (c *sftpConnection) stat(location string) (kind string, size int64, err error) {
	reply, body, err := c.call(packetStat, text(location))
	if err != nil {
		return "", 0, err
	}
	if code, _, err := takeUint(body); reply == packetStatus && err == nil && code == statusNotFound {
		return "", 0, nil
	}
	if err := expect(reply, body, packetAttrs); err != nil {
		return "", 0, err
	}
	flags, rest, err := takeUint(body)
	if err != nil {
		return "", 0, err
	}
	size = -1
	if flags&attrSize != 0 {
		if len(rest) < 8 {
			return "", 0, errShortPacket
		}
		size, rest = int64(binary.BigEndian.Uint64(rest)), rest[8:]
	}
	if flags&attrOwner != 0 {
		if len(rest) < 8 {
			return "", 0, errShortPacket
		}
		rest = rest[8:]
	}
	if flags&attrPermissions == 0 {
		return "", 0, fmt.Errorf("The server does not return the type of \"%s\".", location)
	}
	mode, _, err := takeUint(rest)
	if err != nil {
		return "", 0, err
	}
	switch mode & 0o170000 {
	case 0o040000:
		return "directory", size, nil
	case 0o100000:
		return "file", size, nil
	}
	return "other", size, nil
}

func (c *sftpConnection) kind(location string) (string, error) {
	kind, _, err := c.stat(location)
	return kind, err
}

// makeDirectory creates a directory with its parents. "" and "." are the login directory, which exists.
func (c *sftpConnection) makeDirectory(directory string) error {
	directory = strings.TrimRight(directory, "/")
	if directory == "" || directory == "." {
		return nil
	}
	kind, err := c.kind(directory)
	if err != nil || kind == "directory" {
		return err
	}
	if kind != "" {
		return fmt.Errorf("\"%s\" exists and is not a directory.", directory)
	}
	if err := c.makeDirectory(path.Dir(directory)); err != nil {
		return err
	}
	err = c.status(packetMakeDir, text(directory), make([]byte, 4))
	if _, refused := errors.AsType[*requestFailed](err); refused {
		// Another upload can create the directory at the same time.
		if kind, failed := c.kind(directory); failed != nil {
			return failed
		} else if kind == "directory" {
			return nil
		}
	}
	return err
}

func (c *sftpConnection) upload(location, content string) error {
	const writeCreateTruncate = 0x02 | 0x08 | 0x10
	handle, err := c.handle(packetOpen, text(location), binary.BigEndian.AppendUint32(nil, writeCreateTruncate), make([]byte, 4))
	if err != nil {
		return err
	}
	if err := c.status(packetWrite, text(handle), make([]byte, 8), text(content)); err != nil {
		if failed := c.closeHandle(handle); failed != nil {
			return failed
		}
		return err
	}
	// The server can write the data only on close, so a failed close is a failed upload.
	return c.status(packetClose, text(handle))
}

// download keeps several reads in flight, so that the distance to the server does not limit the speed.
func (c *sftpConnection) download(location string, to io.Writer, size int64) (err error) {
	const openToRead = 0x01
	handle, err := c.handle(packetOpen, text(location), binary.BigEndian.AppendUint32(nil, openToRead), make([]byte, 4))
	if err != nil {
		return err
	}
	type read struct {
		id   uint32
		size int64
	}
	var reads []read
	abandon := func() {
		for _, r := range reads {
			if _, arrived := c.early[r.id]; arrived {
				delete(c.early, r.id)
			} else {
				c.pending[r.id] = false
			}
		}
		reads = nil
	}
	defer func() {
		if c.process != nil {
			abandon()
			if closed := c.closeHandle(handle); err == nil {
				err = closed
			}
		}
	}()
	for offset, requested := int64(0), int64(0); ; {
		for len(reads) < readsInFlight && requested < size {
			length := min(readBytes, size-requested)
			id, err := c.request(packetRead, text(handle), binary.BigEndian.AppendUint64(nil, uint64(requested)), binary.BigEndian.AppendUint32(nil, uint32(length)))
			if err != nil {
				return err
			}
			reads = append(reads, read{id, length})
			requested += length
		}
		if len(reads) == 0 {
			return nil
		}
		next := reads[0]
		reads = reads[1:]
		kind, reply, err := c.reply(next.id)
		if err != nil {
			return err
		}
		if code, _, err := takeUint(reply); kind == packetStatus && err == nil && code == statusEOF {
			return nil
		}
		if err := expect(kind, reply, packetData); err != nil {
			return err
		}
		data, _, err := takeText(reply)
		if err != nil {
			return err
		}
		got := int64(len(data))
		if got > next.size {
			return errors.New("The SFTP server sent more data than Coolify asked for.")
		}
		if got == 0 {
			return errors.New("The SFTP server sent an empty part of the file.")
		}
		if _, err := io.WriteString(to, data); err != nil {
			return err
		}
		if offset += got; got < next.size {
			// A short read: the next reads start at the wrong offset, so read again from here.
			abandon()
			requested = offset
		}
	}
}

// sftpDisk is SftpFilesystemAdapter.
type sftpDisk struct {
	*sftpConnection
	base string
}

func (d *sftpDisk) close() { d.disconnect() }

func (d *sftpDisk) location(name string) string {
	if d.base == "" {
		return cmp.Or(name, ".")
	}
	return strings.TrimRight(d.base+"/"+name, "/")
}

func (d *sftpDisk) list() error {
	err := d.sftpConnection.list(d.location(""))
	if failed, ok := errors.AsType[*requestFailed](err); ok && failed.status == statusNotFound {
		// A directory that does not exist yet has no files. The first upload creates it.
		return nil
	}
	if err != nil {
		return wrap("Unable to list contents for '', shallow listing\n\nReason: ", err)
	}
	return nil
}

func (d *sftpDisk) write(name string) error {
	if err := d.makeDirectory(d.base); err != nil {
		return wrap("Unable to create a directory at "+d.base+". ", err)
	}
	location := d.location(name)
	err := d.makeDirectory(path.Dir(location))
	if err == nil {
		err = d.upload(location, "coolify")
	}
	if err != nil {
		return wrap("Unable to write file at location: "+name+". ", err)
	}
	return nil
}

// remove accepts a file that is gone.
func (d *sftpDisk) remove(name string) error {
	err := d.status(packetRemove, text(d.location(name)))
	if refused, ok := errors.AsType[*requestFailed](err); ok && refused.status == statusNotFound {
		return nil
	}
	return err
}

func (d *sftpDisk) removeEmptyDirectory(name string) (bool, error) {
	err := d.status(packetRemoveDir, text(d.location(name)))
	if _, refused := errors.AsType[*requestFailed](err); refused {
		return false, nil
	}
	return err == nil, err
}

func (d *sftpDisk) isFile(name string) (bool, error) {
	kind, err := d.kind(d.location(name))
	return kind == "file", err
}

func (d *sftpDisk) isDirectory(name string) (bool, error) {
	kind, err := d.kind(d.location(name))
	return kind == "directory", err
}

func (d *sftpDisk) size(name string) (int64, error) {
	kind, size, err := d.stat(d.location(name))
	switch {
	case err != nil:
		return 0, err
	case kind != "file":
		return 0, errors.New("The file does not exist.")
	case size < 0:
		return 0, errors.New("The server does not return the file size.")
	}
	return size, nil
}

func (d *sftpDisk) download(name string, to io.Writer, size int64) error {
	return d.sftpConnection.download(d.location(name), to, size)
}
