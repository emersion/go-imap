package imapclient_test

import (
	"bufio"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/internal/imapwire"
)

var capabilityTests = []struct {
	name string
	data string
	caps imap.CapSet
}{
	{
		name: "multiple spaces",
		data: "CAPABILITY  IMAP4rev1   IDLE",
		caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIdle: {}},
	},
	{
		name: "parenthesis",
		data: "CAPABILITY (IMAP4rev1",
	},
	{
		name: "parenthesis after multiple spaces",
		data: "CAPABILITY IMAP4rev1  (IDLE",
	},
}

func TestWaitGreeting_capability(t *testing.T) {
	for _, tc := range capabilityTests {
		t.Run(tc.name, func(t *testing.T) {
			testCapability(t, tc.caps, func(conn net.Conn) {
				conn.Write([]byte("* OK [" + tc.data + "] hi\r\n"))
			}, func(client *imapclient.Client) (imap.CapSet, error) {
				if err := client.WaitGreeting(); err != nil {
					return nil, err
				}
				return client.Caps(), nil
			})
		})
	}
}

func TestCapability(t *testing.T) {
	for _, tc := range capabilityTests {
		t.Run(tc.name, func(t *testing.T) {
			testCapability(t, tc.caps, func(conn net.Conn) {
				conn.Write([]byte("* OK hi\r\n"))
				bufio.NewReader(conn).ReadString('\n')
				conn.Write([]byte("* " + tc.data + "\r\nT1 OK done\r\n"))
			}, func(client *imapclient.Client) (imap.CapSet, error) {
				return client.Capability().Wait()
			})
		})
	}
}

func testCapability(t *testing.T, want imap.CapSet, serve func(net.Conn), getCaps func(*imapclient.Client) (imap.CapSet, error)) {
	t.Helper()

	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()
	go serve(serverConn)

	client := imapclient.New(clientConn, nil)

	var (
		caps imap.CapSet
		err  error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer client.Close()
		caps, err = getCaps(client)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for capabilities")
	}

	if want == nil {
		var expectErr *imapwire.DecoderExpectError
		if !errors.As(err, &expectErr) {
			t.Fatalf("got error %v, want a decoding error", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("failed to get capabilities: %v", err)
	}
	if !reflect.DeepEqual(caps, want) {
		t.Errorf("got capabilities %v, want %v", caps, want)
	}
}
