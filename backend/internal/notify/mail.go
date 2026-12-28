package notify

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/smtp"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/models"
	"go.laravel.com/crypt"
	"golang.org/x/net/idna"
)

// Mail is a rendered MailMessage.
type Mail struct {
	Subject string
	HTML    string
}

// Provider is enabled_email_provider(): resend, smtp or empty. It takes the columns resend_enabled and smtp_enabled of the
// settings of the instance or of a team.
func Provider(resend, smtp bool) string {
	switch {
	case resend:
		return "resend"
	case smtp:
		return "smtp"
	}
	return ""
}

// mailSettings are the email settings of the instance or of a team. They have decrypted secrets, so never log them.
type mailSettings struct {
	id       int64
	provider string // The result of Provider.
	// A team has no notification sender.
	smtpSender, resendSender, notificationSender address
	resendKey                                    string

	host, encryption, username, password, ehloDomain string
	port, timeout                                    int64
}

func ofInstance(key *crypt.Encrypter, s *models.InstanceSettings) mailSettings {
	return mailSettings{
		id: s.ID, provider: Provider(s.ResendEnabled, s.SMTPEnabled),
		smtpSender:         address{s.SMTPFromName.Text(key), s.SMTPFromAddress.Text(key)},
		resendSender:       address{s.ResendFromName.Text(key), s.ResendFromAddress.Text(key)},
		notificationSender: address{s.NotificationFromName.Text(key), s.NotificationFromAddress.Text(key)},
		resendKey:          s.ResendAPIKey.Text(key),
		host:               s.SMTPHost.Text(key), encryption: phpvalue.OrEmpty(s.SMTPEncryption),
		username: s.SMTPUsername.Text(key), password: s.SMTPPassword.Text(key), ehloDomain: phpvalue.OrEmpty(s.SMTPEhloDomain),
		port: apiwrite.Int(s.SMTPPort), timeout: apiwrite.Int(s.SMTPTimeout),
	}
}

func ofTeam(s *apiwrite.Record) mailSettings {
	return mailSettings{
		id: s.ID(), provider: Provider(apiwrite.Bool(s.Get("resend_enabled")), apiwrite.Bool(s.Get("smtp_enabled"))),
		smtpSender:   address{s.Text("smtp_from_name"), s.Text("smtp_from_address")},
		resendSender: address{s.Text("resend_from_name"), s.Text("resend_from_address")},
		resendKey:    s.Text("resend_api_key"),
		host:         s.Text("smtp_host"), encryption: s.Text("smtp_encryption"), username: s.Text("smtp_username"), password: s.Text("smtp_password"),
		ehloDomain: s.Text("smtp_ehlo_domain"), port: apiwrite.Int(s.Get("smtp_port")), timeout: apiwrite.Int(s.Get("smtp_timeout")),
	}
}

type address struct{ name, email string }

// sender is mail_from_identity().
func sender(settings mailSettings, asNotification bool) (address, error) {
	provider := address{phpvalue.Trim(settings.smtpSender.name), phpvalue.Trim(settings.smtpSender.email)}
	if settings.provider == "resend" {
		provider.name = cmp.Or(phpvalue.Trim(settings.resendSender.name), provider.name)
		provider.email = cmp.Or(phpvalue.Trim(settings.resendSender.email), provider.email)
	}
	from := address{}
	if own := settings.notificationSender; asNotification && phpvalue.Trim(own.email) != "" {
		from = address{phpvalue.Trim(own.name), own.email}
	} else if from.email = provider.email; from.email == "" {
		return from, errors.New("Transactional email sender address is not configured.")
	}
	if from.name == "" {
		from.name = provider.name
	}
	if from.name == "" {
		from.name = "Coolify"
	}
	return from, from.check()
}

var (
	controls = regexp.MustCompile(`[\x00-\x08\x0A-\x1F\x7F]`)
	addrSpec = regexp.MustCompile(`^(?:"(?:[^"\\]|\\.)*"|[^\x00-\x20"()<>\[\]@,;:\\\x7F]+)@(?:\[[^\[\]\\]*\]|[^\x00-\x20"()<>\[\]@,;:\\\x7F]+)$`)
)

// check stops an address that could add a header or an SMTP command.
func (a *address) check() error {
	a.email, a.name = phpvalue.Trim(a.email), phpvalue.Trim(controls.ReplaceAllString(a.name, ""))
	if !addrSpec.MatchString(a.email) {
		return errors.New("The email address does not comply with addr-spec of RFC 2822.")
	}
	return nil
}

func (a address) encoded() string {
	local, domain, _ := strings.Cut(a.email, "@")
	if ascii, err := idna.ToASCII(domain); err == nil {
		return local + "@" + ascii
	}
	return a.email
}

// String is Address::toString() of Symfony.
func (a address) String() string {
	if a.name == "" {
		return a.encoded()
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(a.name) + `" <` + a.encoded() + ">"
}

// SendInstance is send_user_an_email(): an email through the settings of the instance.
func SendInstance(ctx context.Context, d *live.Deps, instance *models.InstanceSettings, mail Mail, asNotification bool, to, cc string) error {
	settings := ofInstance(d.Write.Crypt, instance)
	from, err := sender(settings, asNotification)
	if err != nil {
		return err
	}
	switch settings.provider {
	case "resend":
		list := func(email string) []any {
			if email == "" {
				return []any{}
			}
			return []any{address{email: email}.encoded()}
		}
		replyTo := ""
		if cc != "" {
			replyTo = to
		}
		content, err := sendResend(ctx, d, settings.resendKey, apiwrite.M(
			"from", from.String(), "to", list(to), "cc", list(cc), "bcc", []any{}, "reply_to", list(replyTo),
			"headers", []any{}, "subject", mail.Subject, "html", mail.HTML, "text", nil, "attachments", []any{}, "tags", []any{},
		))
		if err != nil {
			return fmt.Errorf("Request to the Resend API failed. Reason: %w", err)
		}
		if content.Get("id") == nil {
			reason := "Unknown error"
			if message, ok := content.Get("message").(string); ok {
				reason = message
			}
			return errors.New("Request to the Resend API failed. Reason: " + reason)
		}
		return nil
	case "smtp":
		return sendSMTP(ctx, settings, "", envelope{from: from, to: []string{to}, cc: cc, mail: mail, now: d.Now()})
	}
	return ErrNoMailer
}

// ErrNoMailer tells that nobody set up SMTP or Resend.
var ErrNoMailer = errors.New("No email settings found.")

// ResendError is an error that Resend sent as JSON.
type ResendError struct {
	Status  int64
	Name    string
	Message string
}

func (e *ResendError) Error() string { return e.Message }

// errTransport means that Resend gave no usable answer.
type errTransport struct{ error }

var resendErrors = map[string]bool{
	"application_error": true, "concurrent_idempotent_requests": true, "daily_quota_exceeded": true, "internal_server_error": true,
	"invalid_access": true, "invalid_api_key": true, "invalid_attachment": true, "invalid_from_address": true, "invalid_idempotency_key": true,
	"invalid_idempotent_request": true, "invalid_parameter": true, "invalid_region": true, "method_not_allowed": true, "missing_api_key": true,
	"missing_required_field": true, "monthly_quota_exceeded": true, "not_found": true, "rate_limit_exceeded": true, "restricted_api_key": true,
	"security_error": true, "validation_error": true,
}

// sendResend posts to the Resend API like resend-php. It returns the body of an accepted request.
func sendResend(ctx context.Context, d *live.Deps, key string, payload *apiwrite.Map) (*apiwrite.Map, error) {
	base := config.Get().ResendURL
	if base == "" {
		base = "api.resend.com"
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + base
	}
	body, err := apiwrite.Encode(payload)
	if err != nil {
		return nil, err
	}
	response, err := d.HTTP.Do(ctx, outbound.Request{
		Method: http.MethodPost, URL: strings.TrimRight(base, "/") + "/emails", Token: key, Body: body, Redirects: outbound.NoRedirects,
		Header: map[string]string{"Content-Type": "application/json", "User-Agent": "resend-php/" + resendVersion},
	})
	if err != nil {
		return nil, errTransport{err}
	}
	if !strings.Contains(response.Header.Get("Content-Type"), "application/json") {
		return nil, fmt.Errorf("Unexpected Content-Type '%s'. Response body: %s", response.Header.Get("Content-Type"), response.Body[:min(200, len(response.Body))])
	}
	decoded, err := apiwrite.Decode(response.Body)
	if err != nil {
		return nil, errors.New("Resend sent invalid JSON")
	}
	content, _ := decoded.(*apiwrite.Map)
	if response.Status < 400 {
		return content, nil
	}
	if failure := content.Get("error"); failure != nil {
		if inner, ok := failure.(*apiwrite.Map); ok {
			return nil, resendError(inner)
		}
		return nil, &ResendError{Message: apiwrite.String(failure)}
	}
	if name := apiwrite.String(content.Get("name")); resendErrors[name] {
		return nil, resendError(content)
	}
	return content, nil
}

const resendVersion = "1.19.0"

func resendError(content *apiwrite.Map) *ResendError {
	status := content.Get("code")
	if status == nil {
		status = content.Get("statusCode")
	}
	return &ResendError{Status: apiwrite.Int(status), Name: apiwrite.String(content.Get("name")), Message: apiwrite.String(content.Get("message"))}
}

type envelope struct {
	from address
	to   []string
	cc   string
	mail Mail
	now  time.Time
}

// SMTPError has the reply code that Symfony uses as the code of its exception.
type SMTPError struct {
	Code int
	Text string
}

func (e *SMTPError) Error() string { return e.Text }

// connectionProblem is the warning of stream_socket_client() for a failed connection.
func connectionProblem(err error, host, address string) string {
	reason := "Connection timed out"
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return "stream_socket_client(): php_network_getaddresses: getaddrinfo for " + host + " failed: Name or service not known"
	}
	if number, ok := errors.AsType[syscall.Errno](err); ok {
		reason = number.Error()
		reason = phpvalue.UCFirst(reason)
	}
	return "stream_socket_client(): Unable to connect to " + address + " (" + reason + ")"
}

// sendSMTP connects to connect, or to the host of the settings when it is empty. TLS checks the name of the host.
func sendSMTP(ctx context.Context, settings mailSettings, connect string, message envelope) error {
	host := normalizeHost(settings.host)
	port := int(settings.port)
	encryption := strings.ToLower(settings.encryption)
	implicit := encryption == "tls" || encryption != "none" && port == 465
	if port == 0 {
		port = 25
		if implicit {
			port = 465
		}
	}
	timeout := time.Minute
	if settings.timeout > 0 {
		timeout = time.Duration(settings.timeout) * time.Second
	}
	if connect == "" {
		connect = host
	}
	target := net.JoinHostPort(connect, strconv.Itoa(port))
	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", target)
	if err != nil {
		if implicit {
			target = "ssl://" + target
		}
		return fmt.Errorf("Connection could not be established with host \"%s\": %s", target, connectionProblem(err, connect, target))
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn = &deadlineConn{conn, timeout, time.Now().Add(max(sessionLimit, timeout)), replyLimit}
	tlsConfig := &tls.Config{ServerName: host}
	if implicit {
		conn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return smtpError(err)
	}
	defer client.Close()
	domain := settings.ehloDomain
	if domain == "" {
		domain = config.Get().EHLODomain
	}
	if domain == "" {
		domain = "[127.0.0.1]"
	}
	if err := client.Hello(domain); err != nil {
		return smtpError(err)
	}
	found, _ := client.Extension("STARTTLS")
	if encryption == "starttls" && !implicit && !found {
		return errors.New("TLS required but neither TLS or STARTTLS are in use.")
	}
	if found && !implicit && encryption != "none" {
		if err := client.StartTLS(tlsConfig); err != nil {
			return smtpError(err)
		}
	}
	if err := login(client, settings.username, settings.password); err != nil {
		return err
	}
	recipients := message.to
	if message.cc != "" {
		recipients = append(recipients[:len(recipients):len(recipients)], message.cc)
	}
	if err := client.Mail(message.from.encoded()); err != nil {
		return smtpError(err)
	}
	for _, email := range recipients {
		recipient := address{email: email}
		if err := recipient.check(); err != nil {
			return err
		}
		if err := client.Rcpt(recipient.encoded()); err != nil {
			return smtpError(err)
		}
	}
	writer, err := client.Data()
	if err != nil {
		return smtpError(err)
	}
	if _, err := writer.Write(message.bytes()); err != nil {
		return smtpError(err)
	}
	if err := writer.Close(); err != nil {
		return smtpError(err)
	}
	client.Quit() // The server has the message, so an error here is not a failed email.
	return nil
}

// normalizeHost is SafeSmtpHost::normalizeHost().
func normalizeHost(host string) string {
	host = phpvalue.Trim(host)
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return ip.String()
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

const (
	sessionLimit = 5 * time.Minute
	replyLimit   = 1 << 20
)

// deadlineConn gives each read and write its own timeout, as PHP streams do. Teams choose their mail server, so it also limits
// the time and the replies of the whole session.
type deadlineConn struct {
	net.Conn
	timeout time.Duration
	end     time.Time
	left    int // The bytes that the server can still send.
}

func (c *deadlineConn) deadline() time.Time {
	if next := time.Now().Add(c.timeout); next.Before(c.end) {
		return next
	}
	return c.end
}

func (c *deadlineConn) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, errors.New("the server sent too much data")
	}
	c.SetReadDeadline(c.deadline())
	n, err := c.Conn.Read(p[:min(len(p), c.left)])
	c.left -= n
	return n, err
}

func (c *deadlineConn) Write(p []byte) (int, error) {
	c.SetWriteDeadline(c.deadline())
	return c.Conn.Write(p)
}

func smtpError(err error) error {
	if reply, ok := errors.AsType[*textproto.Error](err); ok {
		return &SMTPError{reply.Code, fmt.Sprintf("Expected another reply but got code \"%d\", with message \"%d %s\".", reply.Code, reply.Code, reply.Msg)}
	}
	return &SMTPError{0, "The SMTP connection failed: " + err.Error()}
}

// mechanism is one way to log in. smtp.Client.Auth ends the connection after a failure, so it cannot try the next one.
type mechanism struct {
	name    string
	initial string
	answers []func(challenge []byte) string
}

func (m mechanism) run(client *smtp.Client) error {
	command := "AUTH " + m.name
	if m.initial != "" {
		command += " " + base64.StdEncoding.EncodeToString([]byte(m.initial))
	}
	code, reply, err := exchange(client, command)
	for _, answer := range m.answers {
		if err != nil || code != 334 {
			break
		}
		challenge, _ := base64.StdEncoding.DecodeString(reply)
		code, reply, err = exchange(client, base64.StdEncoding.EncodeToString([]byte(answer(challenge))))
	}
	if err == nil && code != 235 {
		err = &textproto.Error{Code: code, Msg: reply}
	}
	return err
}

func exchange(client *smtp.Client, line string) (int, string, error) {
	id, err := client.Text.Cmd("%s", line)
	if err != nil {
		return 0, "", err
	}
	client.Text.StartResponse(id)
	defer client.Text.EndResponse(id)
	return client.Text.ReadResponse(0)
}

// login tries the mechanisms in the order of EsmtpTransport.
func login(client *smtp.Client, username, password string) error {
	found, modes := client.Extension("AUTH")
	if !found || username == "" || username == "0" {
		return nil
	}
	text := func(value string) func([]byte) string { return func([]byte) string { return value } }
	mechanisms := []mechanism{
		{name: "CRAM-MD5", answers: []func([]byte) string{func(challenge []byte) string {
			mac := hmac.New(md5.New, []byte(password))
			mac.Write(challenge)
			return username + " " + hex.EncodeToString(mac.Sum(nil))
		}}},
		{name: "LOGIN", answers: []func([]byte) string{text(username), text(password)}},
		{name: "PLAIN", initial: username + "\x00" + username + "\x00" + password},
		{name: "XOAUTH2", initial: "user=" + username + "\x01auth=Bearer " + password + "\x01\x01"},
	}
	supported := " " + strings.ToUpper(modes) + " "
	code, tried := 0, false
	for _, m := range mechanisms {
		if !strings.Contains(supported, " "+m.name+" ") {
			continue
		}
		tried = true
		err := m.run(client)
		if err == nil {
			return nil
		}
		reply, ok := errors.AsType[*textproto.Error](err)
		if !ok {
			return smtpError(err)
		}
		code = reply.Code
		client.Reset()
	}
	if !tried {
		return &SMTPError{504, fmt.Sprintf("Failed to find an authenticator supported by the SMTP server, which currently supports: %q.", strings.ToLower(modes))}
	}
	// The replies of the server can repeat the credentials, so they stay out.
	return &SMTPError{code, "Failed to authenticate on SMTP server."}
}

func (e envelope) bytes() []byte {
	var out bytes.Buffer
	header := func(name, value string) { fmt.Fprintf(&out, "%s: %s\r\n", name, value) }
	from := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(e.from.name) + `"`
	if encoded := mime.QEncoding.Encode("utf-8", e.from.name); encoded != e.from.name {
		from = encoded
	}
	header("From", from+" <"+e.from.encoded()+">")
	to := make([]string, len(e.to))
	for i, email := range e.to {
		to[i] = address{email: email}.encoded()
	}
	header("To", strings.Join(to, ",\r\n "))
	if e.cc != "" {
		header("Reply-To", to[0])
		header("Cc", address{email: e.cc}.encoded())
	}
	header("Subject", mime.QEncoding.Encode("utf-8", strings.NewReplacer("\r", "", "\n", "").Replace(e.mail.Subject)))
	id := make([]byte, 16)
	rand.Read(id)
	_, domain, _ := strings.Cut(e.from.encoded(), "@")
	header("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Date", e.now.UTC().Format(time.RFC1123Z))
	header("Content-Type", "text/html; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	out.WriteString("\r\n")
	body := quotedprintable.NewWriter(&out)
	io.WriteString(body, e.mail.HTML)
	body.Close()
	out.WriteString("\r\n") // Symfony sends a line break before the final dot.
	return out.Bytes()
}
