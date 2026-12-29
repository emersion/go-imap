package imapserver_test

import (
	"bufio"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

type appendLimitSession struct {
	imapserver.Session
	limit uint32
	calls *int32
}

func (s *appendLimitSession) AppendLimit() uint32 {
	atomic.AddInt32(s.calls, 1)
	return s.limit
}

func startAppendTestServer(t *testing.T, limit uint32, calls *int32) (net.Conn, func()) {
	t.Helper()
	memServer := imapmemserver.New()
	user := imapmemserver.NewUser("user", "pass")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatalf("user.Create() = %v", err)
	}
	memServer.AddUser(user)

	server := imapserver.New(&imapserver.Options{
		NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return &appendLimitSession{
				Session: memServer.NewSession(),
				limit:   limit,
				calls:   calls,
			}, nil, nil
		},
		InsecureAuth: true,
		Caps: imap.CapSet{
			imap.CapIMAP4rev1:    {},
			imap.CapLiteralMinus: {},
		},
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	go func() {
		_ = server.Serve(ln)
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		_ = server.Close()
		t.Fatalf("net.Dial() = %v", err)
	}
	return conn, func() {
		_ = conn.Close()
		_ = server.Close()
	}
}

func TestAppend_unauthenticatedAndLimit(t *testing.T) {
	var limitCalls int32
	conn, cleanup := startAppendTestServer(t, 64, &limitCalls)
	defer cleanup()

	br := bufio.NewReader(conn)
	if _, err := br.ReadString('\n'); err != nil {
		t.Fatalf("reading greeting: %v", err)
	}

	// 1. Unauthenticated synchronizing APPEND must fail immediately with BAD
	// without sending "+", without calling AppendLimit(), and keep connection alive.
	if _, err := io.WriteString(conn, "A1 APPEND INBOX {1024}\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() = %v", err)
	}
	if !strings.HasPrefix(line, "A1 BAD ") {
		t.Fatalf("unauthenticated sync APPEND = %q, want A1 BAD (no continuation)", line)
	}
	if got := atomic.LoadInt32(&limitCalls); got != 0 {
		t.Fatalf("AppendLimit() called %d times before auth, want 0", got)
	}

	// 2. Unauthenticated small non-synchronizing APPEND (<= 4096) drains and keeps connection alive.
	if _, err := io.WriteString(conn, "A2 APPEND INBOX {5+}\r\nhello\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	line, err = br.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() = %v", err)
	}
	if !strings.HasPrefix(line, "A2 BAD ") {
		t.Fatalf("unauthenticated small non-sync APPEND = %q, want A2 BAD", line)
	}
	if got := atomic.LoadInt32(&limitCalls); got != 0 {
		t.Fatalf("AppendLimit() called %d times before auth, want 0", got)
	}

	// 3. Connection remains usable for LOGIN, and oversized synchronizing APPEND
	// after LOGIN returns NO [TOOBIG] without closing the connection.
	if _, err := io.WriteString(conn, "A3 LOGIN user pass\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	for {
		line, err = br.ReadString('\n')
		if err != nil {
			t.Fatalf("ReadString() = %v", err)
		}
		if strings.HasPrefix(line, "A3 ") {
			break
		}
	}
	if !strings.HasPrefix(line, "A3 OK ") {
		t.Fatalf("LOGIN = %q, want A3 OK", line)
	}

	if _, err := io.WriteString(conn, "A4 APPEND INBOX {128}\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	line, err = br.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() = %v", err)
	}
	if !strings.HasPrefix(line, "A4 NO [TOOBIG] ") {
		t.Fatalf("oversized sync APPEND = %q, want A4 NO [TOOBIG]", line)
	}

	// Connection must still be alive after NO [TOOBIG] on a synchronizing literal.
	if _, err := io.WriteString(conn, "A5 NOOP\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	line, err = br.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() after TOOBIG = %v", err)
	}
	if !strings.HasPrefix(line, "A5 OK ") {
		t.Fatalf("NOOP after TOOBIG = %q, want A5 OK", line)
	}
}

func TestAppend_unauthenticatedOversizedNonSyncCloses(t *testing.T) {
	var limitCalls int32
	conn, cleanup := startAppendTestServer(t, 1024*1024, &limitCalls)
	defer cleanup()

	br := bufio.NewReader(conn)
	if _, err := br.ReadString('\n'); err != nil {
		t.Fatalf("reading greeting: %v", err)
	}

	if _, err := io.WriteString(conn, "A1 APPEND INBOX {8192+}\r\n"); err != nil {
		t.Fatalf("WriteString() = %v", err)
	}
	line1, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() line1 = %v", err)
	}
	if !strings.HasPrefix(line1, "A1 BAD ") {
		t.Fatalf("line1 = %q, want A1 BAD", line1)
	}
	line2, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() line2 = %v", err)
	}
	if !strings.HasPrefix(line2, "* BYE ") {
		t.Fatalf("line2 = %q, want * BYE", line2)
	}
	if got := atomic.LoadInt32(&limitCalls); got != 0 {
		t.Fatalf("AppendLimit() called %d times before auth, want 0", got)
	}
}
