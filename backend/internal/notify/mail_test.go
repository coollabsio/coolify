package notify

import (
	"bufio"
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func smtpTestServer(t *testing.T) (port int64, sent func() bool) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var mu sync.Mutex
	messageSent := false
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		read := bufio.NewReader(conn)
		write := func(line string) { conn.Write([]byte(line + "\r\n")) }
		write("220 test")
		for {
			line, err := read.ReadString('\n')
			if err != nil {
				return
			}
			command := strings.ToUpper(strings.SplitN(strings.TrimRight(line, "\r\n"), " ", 2)[0])
			switch command {
			case "EHLO":
				write("250-test")
				write("250 AUTH LOGIN PLAIN")
			case "MAIL":
				mu.Lock()
				messageSent = true
				mu.Unlock()
				write("250 ok")
			case "RCPT":
				write("250 ok")
			case "DATA":
				write("354 go")
				for {
					part, err := read.ReadString('\n')
					if err != nil || part == ".\r\n" {
						break
					}
				}
				write("250 queued")
			case "QUIT":
				write("221 bye")
				return
			default:
				write("250 ok")
			}
		}
	}()
	return int64(listener.Addr().(*net.TCPAddr).Port), func() bool {
		mu.Lock()
		defer mu.Unlock()
		return messageSent
	}
}

func TestStartTLSRequiresTheServerToOfferEncryption(t *testing.T) {
	for _, test := range []struct {
		name, encryption string
		wantError        bool
	}{
		{"starttls refused", "starttls", true},
		{"none allowed", "none", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			port, sent := smtpTestServer(t)
			settings := mailSettings{host: "127.0.0.1", port: port, encryption: test.encryption}
			message := envelope{from: address{email: "from@example.com"}, to: []string{"to@example.com"}, mail: Mail{Subject: "Test", HTML: "hello"}, now: time.Now()}
			err := sendSMTP(context.Background(), settings, "", message)
			if test.wantError {
				if err == nil || !strings.Contains(err.Error(), "TLS required") {
					t.Fatalf("got error %v, want TLS required", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if sent() != !test.wantError {
				t.Errorf("message sent is %v, want %v", sent(), !test.wantError)
			}
		})
	}
}
