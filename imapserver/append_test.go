package imapserver_test

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

type appendLimitSession struct {
	imapserver.Session
	limit uint32
}

func (s *appendLimitSession) AppendLimit() uint32 {
	return s.limit
}

func readLine(t *testing.T, br *bufio.Reader) string {
	t.Helper()
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("reading a response line: %v", err)
	}
	return strings.TrimRight(line, "\r\n")
}

func readTagged(t *testing.T, br *bufio.Reader, tag string) string {
	t.Helper()
	for {
		line := readLine(t, br)
		if strings.HasPrefix(line, tag+" ") {
			return line
		}
	}
}

// A rejected synchronizing literal must not take the connection down: the
// client waits for a continuation request and never sends the payload, so the
// server can answer NO and keep serving the session.
func TestRejectedSyncLiteralKeepsConnection(t *testing.T) {
	memServer := imapmemserver.New()
	user := imapmemserver.NewUser("user", "pass")
	user.Create("INBOX", nil)
	memServer.AddUser(user)

	server := imapserver.New(&imapserver.Options{
		NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return &appendLimitSession{Session: memServer.NewSession(), limit: 1001}, nil, nil
		},
		InsecureAuth: true,
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}},
	})

	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	defer ln.Close()

	go func() {
		if err := server.Serve(ln); err != nil {
			t.Logf("Serve() = %v", err)
		}
	}()
	defer server.Close()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("net.Dial() = %v", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("SetDeadline() = %v", err)
	}

	br := bufio.NewReader(conn)
	readLine(t, br) // greeting

	fmt.Fprintf(conn, "a1 LOGIN user pass\r\n")
	if line := readTagged(t, br, "a1"); !strings.HasPrefix(line, "a1 OK") {
		t.Fatalf("LOGIN = %q, want OK", line)
	}

	fmt.Fprintf(conn, "a2 APPEND INBOX {1002}\r\n")
	line := readLine(t, br)
	if !strings.HasPrefix(line, "a2 NO") || !strings.Contains(line, "TOOBIG") {
		t.Fatalf("oversized synchronizing literal = %q, want a2 NO [TOOBIG]", line)
	}

	fmt.Fprintf(conn, "a3 NOOP\r\n")
	line = readLine(t, br)
	if !strings.HasPrefix(line, "a3 OK") {
		t.Fatalf("NOOP after a rejected synchronizing literal = %q, want a3 OK", line)
	}
}
