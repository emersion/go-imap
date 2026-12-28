package imapclient_test

import (
	"bufio"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

func TestStartTLS_waitForGreeting(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()

	errCh := make(chan error, 1)
	go func() {
		client, err := imapclient.NewStartTLS(clientConn, nil)
		if err == nil {
			client.Close()
		}
		errCh <- err
	}()

	// The client must stay silent until the server has sent its greeting
	serverConn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	buf := make([]byte, 64)
	if n, err := serverConn.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Read() before greeting = %q, %v, want a timeout", buf[:n], err)
	}
	serverConn.SetReadDeadline(time.Time{})

	if _, err := io.WriteString(serverConn, "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready\r\n"); err != nil {
		t.Fatalf("failed to write greeting: %v", err)
	}

	line, err := bufio.NewReader(serverConn).ReadString('\n')
	if err != nil {
		t.Fatalf("failed to read command: %v", err)
	} else if line != "T1 STARTTLS\r\n" {
		t.Fatalf("got command %q, want STARTTLS", line)
	}

	if _, err := io.WriteString(serverConn, "T1 NO not available\r\n"); err != nil {
		t.Fatalf("failed to write response: %v", err)
	}
	if err := <-errCh; err == nil {
		t.Fatalf("NewStartTLS() = nil, want an error")
	}
}

func TestStartTLS(t *testing.T) {
	conn, server := newMemClientServerPair(t)
	defer conn.Close()
	defer server.Close()

	options := imapclient.Options{
		TLSConfig: &tls.Config{InsecureSkipVerify: true},
	}
	client, err := imapclient.NewStartTLS(conn, &options)
	if err != nil {
		t.Fatalf("NewStartTLS() = %v", err)
	}
	defer client.Close()

	if err := client.Noop().Wait(); err != nil {
		t.Fatalf("Noop().Wait() = %v", err)
	}
}
