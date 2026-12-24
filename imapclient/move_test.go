package imapclient_test

import (
	"net"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// newMoveFallbackClient returns a client connected to a server which doesn't
// support MOVE. INBOX is selected and contains a single message.
func newMoveFallbackClient(t *testing.T) *imapclient.Client {
	user := imapmemserver.NewUser(testUsername, testPassword)
	for _, name := range []string{"INBOX", "Archive"} {
		if err := user.Create(name, nil); err != nil {
			t.Fatalf("Create(%q) = %v", name, err)
		}
	}
	memServer := imapmemserver.New()
	memServer.AddUser(user)

	server := imapserver.New(&imapserver.Options{
		NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return memServer.NewSession(), nil, nil
		},
		InsecureAuth: true,
		Caps: imap.CapSet{
			imap.CapIMAP4rev1: {},
			imap.CapUIDPlus:   {},
		},
	})

	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })

	client, err := imapclient.DialInsecure(ln.Addr().String(), nil)
	if err != nil {
		t.Fatalf("DialInsecure() = %v", err)
	}
	t.Cleanup(func() { client.Close() })

	if err := client.Login(testUsername, testPassword).Wait(); err != nil {
		t.Fatalf("Login().Wait() = %v", err)
	}

	appendCmd := client.Append("INBOX", int64(len(simpleRawMessage)), nil)
	appendCmd.Write([]byte(simpleRawMessage))
	appendCmd.Close()
	if _, err := appendCmd.Wait(); err != nil {
		t.Fatalf("Append().Wait() = %v", err)
	}
	if _, err := client.Select("INBOX", nil).Wait(); err != nil {
		t.Fatalf("Select().Wait() = %v", err)
	}
	return client
}

func numMessages(t *testing.T, client *imapclient.Client, mailbox string) uint32 {
	data, err := client.Status(mailbox, &imap.StatusOptions{NumMessages: true}).Wait()
	if err != nil {
		t.Fatalf("Status(%q).Wait() = %v", mailbox, err)
	}
	return *data.NumMessages
}

func TestMove_fallback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		numSet imap.NumSet
	}{
		{"seq", imap.SeqSetNum(1)},
		{"uid", imap.UIDSetNum(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newMoveFallbackClient(t)

			if _, err := client.Move(tc.numSet, "Archive").Wait(); err != nil {
				t.Fatalf("Move().Wait() = %v", err)
			}
			if n := numMessages(t, client, "INBOX"); n != 0 {
				t.Errorf("INBOX has %v messages, want 0", n)
			}
			if n := numMessages(t, client, "Archive"); n != 1 {
				t.Errorf("Archive has %v messages, want 1", n)
			}
		})
	}
}

// If COPY fails, the messages must not be deleted from the source mailbox.
func TestMove_fallbackCopyError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		numSet imap.NumSet
	}{
		{"seq", imap.SeqSetNum(1)},
		{"uid", imap.UIDSetNum(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newMoveFallbackClient(t)

			if _, err := client.Move(tc.numSet, "Missing").Wait(); err == nil {
				t.Fatal("Move().Wait() = nil, want an error")
			}
			if n := numMessages(t, client, "INBOX"); n != 1 {
				t.Errorf("INBOX has %v messages, want 1", n)
			}
		})
	}
}
