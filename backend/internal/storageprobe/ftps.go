package storageprobe

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ftpsConnectTime = 15 * time.Second
	ftpsRequestTime = 30 * time.Second
)

// ftpsDisk is FtpsFilesystemAdapter: FTP with explicit TLS on the control and on the data connection. It connects only
// to the checked address, and never to an address from the server. Each request logs in again, as curl does.
type ftpsDisk struct {
	ctx            context.Context
	host, address  string
	port           int
	user, password string
	base           string
}

func (d *ftpsDisk) close() {}

type ftpsSession struct {
	disk     *ftpsDisk
	control  net.Conn
	reader   *textproto.Reader
	config   *tls.Config
	deadline time.Time
	// ready means that the server accepted the login.
	ready bool
}

// session logs in and runs one request.
func (d *ftpsDisk) session(run func(s *ftpsSession) error) error {
	ctx, cancel := context.WithTimeout(d.ctx, ftpsRequestTime)
	defer cancel()
	started := time.Now()
	s := &ftpsSession{disk: d, config: &tls.Config{ServerName: d.host, MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(1)}}
	s.deadline, _ = ctx.Deadline()
	err := s.login(ctx)
	if err == nil {
		err = run(s)
	}
	if s.control != nil {
		if s.ready {
			_, _ = io.WriteString(s.control, "QUIT\r\n")
		}
		s.control.Close()
	}
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	if err == nil {
		return nil
	}
	return &ftpsFailed{"FTPS request failed: " + d.describe(err, started), errors.Is(err, errFTPSNotFound)}
}

// ftpsFailed is FtpsRequestFailed.
type ftpsFailed struct {
	message  string
	notFound bool
}

func (e *ftpsFailed) Error() string { return e.message }

// errFTPSNotFound marks a directory that the server refused to enter, and a file that does not exist.
var errFTPSNotFound = errors.New("not found")

// describe uses the words of curl.
func (d *ftpsDisk) describe(err error, started time.Time) string {
	elapsed := time.Since(started).Milliseconds()
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certificate x509.CertificateInvalidError
	var record tls.RecordHeaderError
	var network net.Error
	var operation *net.OpError
	switch {
	case errors.As(err, &network) && network.Timeout():
		return fmt.Sprintf("Operation timed out after %d milliseconds", elapsed)
	case errors.As(err, &hostname):
		return fmt.Sprintf("SSL: no alternative certificate subject name matches target host name '%s'", d.host)
	case errors.As(err, &authority):
		if authority.Cert != nil && authority.Cert.Issuer.String() == authority.Cert.Subject.String() {
			return "SSL certificate problem: self-signed certificate"
		}
		return "SSL certificate problem: unable to get local issuer certificate"
	case errors.As(err, &certificate):
		if certificate.Reason == x509.Expired {
			return "SSL certificate problem: certificate has expired"
		}
		return "SSL certificate problem: " + certificate.Error()
	case errors.As(err, &record):
		return "TLS connect error"
	case errors.As(err, &operation) && operation.Op == "dial":
		return fmt.Sprintf("Failed to connect to %s port %d after %d ms: Could not connect to server", d.host, d.port, elapsed)
	case errors.Is(err, io.EOF):
		return "response reading failed (errno: 0)"
	}
	return err.Error()
}

func (s *ftpsSession) dial(ctx context.Context, port int) (net.Conn, error) {
	conn, err := (&net.Dialer{Timeout: ftpsConnectTime}).DialContext(ctx, "tcp", net.JoinHostPort(s.disk.address, strconv.Itoa(port)))
	if err == nil {
		err = conn.SetDeadline(s.deadline)
	}
	return conn, err
}

func (s *ftpsSession) use(conn net.Conn) {
	s.control = conn
	s.reader = textproto.NewReader(bufio.NewReader(io.LimitReader(conn, 1<<20)))
}

func (s *ftpsSession) login(ctx context.Context) error {
	conn, err := s.dial(ctx, s.disk.port)
	if err != nil {
		return err
	}
	s.use(conn)
	code, _, err := s.reader.ReadResponse(0)
	if err != nil {
		return err
	}
	if code != 220 && code != 230 {
		return fmt.Errorf("Got a %03d ftp-server response when 220 was expected", code)
	}
	for _, name := range []string{"SSL", "TLS"} {
		if code, _, err = s.command("AUTH " + name); err != nil {
			return err
		}
		if code == 234 || code == 334 {
			break
		}
	}
	if code != 234 && code != 334 {
		return errors.New("Requested SSL level failed")
	}
	secure := tls.Client(conn, s.config)
	if err := secure.HandshakeContext(ctx); err != nil {
		return err
	}
	s.use(secure)
	if code, _, err = s.command("USER " + s.disk.user); err != nil {
		return err
	}
	if code == 331 {
		if code, _, err = s.command("PASS " + s.disk.password); err != nil {
			return err
		}
	}
	if code/100 != 2 {
		return fmt.Errorf("Access denied: %03d", code)
	}
	if _, _, err = s.command("PBSZ 0"); err != nil {
		return err
	}
	if code, _, err = s.command("PROT P"); err != nil {
		return err
	}
	if code/100 != 2 {
		// Without PROT P the data connection would send the backup in plain text.
		return errors.New("Requested SSL level failed")
	}
	s.ready = true
	_, _, err = s.command("PWD")
	return err
}

// command refuses a line break, which would end the command and start another one.
func (s *ftpsSession) command(line string) (int, string, error) {
	if HasControlCharacters(line) {
		return 0, "", errors.New("The path contains control characters.")
	}
	if _, err := io.WriteString(s.control, line+"\r\n"); err != nil {
		return 0, "", err
	}
	return s.reader.ReadResponse(0)
}

// enter changes to a directory, one name at a time as curl does. create makes the names that are missing.
func (s *ftpsSession) enter(base string, create bool) error {
	names := strings.FieldsFunc(base, func(r rune) bool { return r == '/' })
	if strings.HasPrefix(base, "/") {
		names = append([]string{"/"}, names...)
	}
	for _, name := range names {
		code, _, err := s.command("CWD " + name)
		if err == nil && code/100 != 2 && create {
			if code, _, err = s.command("MKD " + name); err == nil && code/100 != 2 {
				return fmt.Errorf("Failed to MKD dir: %03d", code)
			}
			if err == nil {
				code, _, err = s.command("CWD " + name)
			}
		}
		if err != nil {
			return err
		}
		if code/100 != 2 {
			return &failure{"Server denied you to change to the given directory", errFTPSNotFound}
		}
	}
	return nil
}

var (
	extendedPort = regexp.MustCompile(`\(\D\D\D(\d{1,5})\D\)`)
	passivePort  = regexp.MustCompile(`\d{1,3},\d{1,3},\d{1,3},\d{1,3},(\d{1,3}),(\d{1,3})`)
)

// open makes the data connection. The address in the reply to PASV is ignored.
func (s *ftpsSession) open() (net.Conn, error) {
	code, reply, err := s.command("EPSV")
	if err != nil {
		return nil, err
	}
	port := 0
	if match := extendedPort.FindStringSubmatch(reply); code == 229 && match != nil {
		port, _ = strconv.Atoi(match[1])
	} else {
		if code, reply, err = s.command("PASV"); err != nil {
			return nil, err
		}
		match := passivePort.FindStringSubmatch(reply)
		if code != 227 || match == nil {
			return nil, errors.New("Failed EPSV attempt, exiting")
		}
		high, _ := strconv.Atoi(match[1])
		low, _ := strconv.Atoi(match[2])
		port = high<<8 + low
	}
	return s.dial(s.disk.ctx, port)
}

// transfer runs one command with a data connection. Many servers accept the data connection only with the TLS session
// of the control connection, which the session cache of the config resumes.
// before has commands whose answer does not matter.
func (s *ftpsSession) transfer(kind, command string, refused func(code int) error, run func(net.Conn) error, before ...string) error {
	raw, err := s.open()
	if err != nil {
		return err
	}
	defer raw.Close()
	if _, _, err := s.command("TYPE " + kind); err != nil {
		return err
	}
	for _, line := range before {
		if _, _, err := s.command(line); err != nil {
			return err
		}
	}
	code, _, err := s.command(command)
	if err != nil {
		return err
	}
	if code/100 != 1 {
		return refused(code)
	}
	data := tls.Client(raw, s.config)
	if err := run(data); err != nil {
		return err
	}
	if err := data.Close(); err != nil {
		return err
	}
	code, _, err = s.reader.ReadResponse(0)
	if err == nil && code/100 != 2 {
		err = fmt.Errorf("server did not report OK, got %d", code)
	}
	return err
}

func (d *ftpsDisk) list() error {
	err := d.session(func(s *ftpsSession) error {
		if err := s.enter(d.base, false); err != nil {
			return err
		}
		return s.transfer("A", "NLST", func(code int) error {
			if code == 450 {
				return nil
			}
			return fmt.Errorf("RETR response: %03d", code)
		}, func(data net.Conn) error {
			_, err := io.Copy(io.Discard, io.LimitReader(data, 64<<20))
			if errors.Is(err, io.ErrUnexpectedEOF) {
				// Some servers close without a TLS notice. The reply on the control connection tells if the list is complete.
				err = nil
			}
			return err
		})
	})
	if err != nil {
		return wrap("Unable to list contents for '', shallow listing\n\nReason: ", err)
	}
	return nil
}

func (d *ftpsDisk) write(name string) error {
	err := d.session(func(s *ftpsSession) error {
		if err := s.enter(d.base, true); err != nil {
			return err
		}
		return s.transfer("I", "STOR "+name, func(code int) error { return fmt.Errorf("Failed FTP upload: %d", code) }, func(data net.Conn) error {
			_, err := io.WriteString(data, "coolify")
			return err
		})
	})
	if err != nil {
		return wrap("Unable to write file at location: "+name+". ", err)
	}
	return nil
}

// download has no total time limit. It fails when the server sends nothing for a minute.
func (d *ftpsDisk) download(name string, to io.Writer, size int64) error {
	return d.session(func(s *ftpsSession) error {
		directory, file := d.split(name)
		if err := s.enter(directory, false); err != nil {
			return err
		}
		return s.transfer("I", "RETR "+file, func(code int) error { return fmt.Errorf("RETR response: %03d", code) }, func(data net.Conn) error {
			buffer, received := make([]byte, 64<<10), int64(0)
			for {
				if err := data.SetDeadline(time.Now().Add(stallTime)); err != nil {
					return err
				}
				n, err := data.Read(buffer)
				if received += int64(n); received > size {
					return errors.New("The server sent more data than the file size.")
				}
				if n > 0 {
					if _, err := to.Write(buffer[:n]); err != nil {
						return err
					}
				}
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					// Some servers close without a TLS notice. The caller checks the size.
					deadline := time.Now().Add(stallTime)
					return errors.Join(data.SetDeadline(deadline), s.control.SetDeadline(deadline))
				}
				if err != nil {
					return err
				}
			}
		}, "SIZE "+file)
	})
}

func (d *ftpsDisk) remove(name string) error { return d.command("DELE", name) }

// command sends a command with a path after the login.
func (d *ftpsDisk) command(command, name string) error {
	return d.session(func(s *ftpsSession) error {
		code, _, err := s.command(command + " " + d.path(name))
		if err == nil && code/100 != 2 {
			err = fmt.Errorf("QUOT command failed with %d", code)
		}
		if err != nil {
			return err
		}
		return s.enter(d.base, false)
	})
}

func (d *ftpsDisk) removeEmptyDirectory(name string) (bool, error) {
	err := d.command("RMD", name)
	if d.ctx.Err() != nil {
		return false, d.ctx.Err()
	}
	return err == nil, nil
}

// info is a request without a transfer. The size is -1 when the server does not know it.
func (d *ftpsDisk) info(name string, modified bool) (size int64, err error) {
	err = d.session(func(s *ftpsSession) error {
		directory, file := d.split(name)
		if err := s.enter(directory, false); err != nil {
			return err
		}
		if modified {
			if _, _, err := s.command("MDTM " + file); err != nil {
				return err
			}
		}
		if code, _, err := s.command("TYPE I"); err != nil {
			return err
		} else if code/100 != 2 {
			return errors.New("Couldn't set desired mode")
		}
		code, reply, err := s.command("SIZE " + file)
		if err != nil {
			return err
		}
		size = -1
		switch code {
		case 213:
			fields := strings.Fields(reply)
			if len(fields) > 0 {
				if n, err := strconv.ParseInt(fields[len(fields)-1], 10, 64); err == nil {
					size = n
				}
			}
		case 550:
			return &failure{"The file does not exist", errFTPSNotFound}
		}
		_, _, err = s.command("REST 0")
		return err
	})
	return size, err
}

// found reads a failure that means that the entry does not exist.
func found(err error) (bool, error) {
	if failed, ok := errors.AsType[*ftpsFailed](err); ok && failed.notFound {
		return false, nil
	}
	return err == nil, err
}

func (d *ftpsDisk) isFile(name string) (bool, error) {
	_, err := d.info(name, false)
	return found(err)
}

func (d *ftpsDisk) isDirectory(name string) (bool, error) {
	return found(d.session(func(s *ftpsSession) error { return s.enter(d.path(name), false) }))
}

func (d *ftpsDisk) size(name string) (int64, error) {
	size, err := d.info(name, true)
	if err == nil && size < 0 {
		err = errors.New("The server does not return the file size.")
	}
	return size, err
}

// split gives the directory and the name of a file.
func (d *ftpsDisk) split(name string) (directory, file string) {
	full := d.path(name)
	cut := strings.LastIndex(full, "/") + 1
	return strings.TrimSuffix(full[:cut], "/"), full[cut:]
}

func (d *ftpsDisk) path(name string) string {
	if d.base == "" {
		return name
	}
	return d.base + "/" + name
}
