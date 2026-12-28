package imapclient_test

import (
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestRenameInbox(t *testing.T) {
	client, server := newClientServerPair(t, imap.ConnStateSelected)
	defer client.Close()
	defer server.Close()

	if _, ok := server.(*dovecotServer); ok {
		t.Skip("Dovecot refuses to rename INBOX in this setup")
	}

	if err := client.Rename("INBOX", "Old", nil).Wait(); err != nil {
		t.Fatalf("Rename() = %v", err)
	}

	for mailbox, want := range map[string]uint32{"INBOX": 0, "Old": 1} {
		data, err := client.Status(mailbox, &imap.StatusOptions{NumMessages: true}).Wait()
		if err != nil {
			t.Fatalf("Status(%q) = %v", mailbox, err)
		} else if data.NumMessages == nil || *data.NumMessages != want {
			t.Errorf("Status(%q).NumMessages = %v, want %v", mailbox, data.NumMessages, want)
		}
	}
}
