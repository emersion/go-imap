package imapserver_test

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

func readUntilTagged(t *testing.T, br *bufio.Reader, tag string) string {
	t.Helper()
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("ReadString() = %v", err)
		}
		if strings.HasPrefix(line, tag+" ") {
			return line
		}
	}
}

func TestCheckState(t *testing.T) {
	memServer := imapmemserver.New()
	user := imapmemserver.NewUser("user", "pass")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatalf("user.Create() = %v", err)
	}
	memServer.AddUser(user)

	server := imapserver.New(&imapserver.Options{
		NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return memServer.NewSession(), nil, nil
		},
		InsecureAuth: true,
		Caps: imap.CapSet{
			imap.CapIMAP4rev1: {},
		},
	})
	defer server.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	go func() {
		_ = server.Serve(ln)
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("net.Dial() = %v", err)
	}
	defer conn.Close()

	br := bufio.NewReader(conn)
	if _, err := br.ReadString('\n'); err != nil {
		t.Fatalf("reading greeting: %v", err)
	}

	// Not authenticated: NOOP succeeds, CHECK must be rejected with BAD.
	if _, err := io.WriteString(conn, "A1 NOOP\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	if got := readUntilTagged(t, br, "A1"); !strings.HasPrefix(got, "A1 OK ") {
		t.Fatalf("NOOP before auth = %q, want A1 OK", got)
	}

	if _, err := io.WriteString(conn, "A2 CHECK\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	if got := readUntilTagged(t, br, "A2"); !strings.HasPrefix(got, "A2 BAD ") {
		t.Fatalf("CHECK before auth = %q, want A2 BAD", got)
	}

	// Authenticated (not selected): CHECK must still be rejected with BAD.
	if _, err := io.WriteString(conn, "A3 LOGIN user pass\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	if got := readUntilTagged(t, br, "A3"); !strings.HasPrefix(got, "A3 OK ") {
		t.Fatalf("LOGIN = %q, want A3 OK", got)
	}

	if _, err := io.WriteString(conn, "A4 CHECK\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	if got := readUntilTagged(t, br, "A4"); !strings.HasPrefix(got, "A4 BAD ") {
		t.Fatalf("CHECK in authenticated state = %q, want A4 BAD", got)
	}

	// Selected: CHECK must succeed with OK.
	if _, err := io.WriteString(conn, "A5 SELECT INBOX\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	if got := readUntilTagged(t, br, "A5"); !strings.HasPrefix(got, "A5 OK ") {
		t.Fatalf("SELECT = %q, want A5 OK", got)
	}

	if _, err := io.WriteString(conn, "A6 CHECK\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	if got := readUntilTagged(t, br, "A6"); !strings.HasPrefix(got, "A6 OK ") {
		t.Fatalf("CHECK in selected state = %q, want A6 OK", got)
	}
}
