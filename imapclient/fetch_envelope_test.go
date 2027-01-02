package imapclient_test

import (
	"reflect"
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestFetchEnvelopeAddressGroup(t *testing.T) {
	client, server := newClientServerPair(t, imap.ConnStateSelected)
	defer client.Close()
	defer server.Close()

	raw := "From: Jane Doe <jane@example.org>\r\n" +
		"To: group: g1@d1.org, g2@d2.org;\r\n" +
		"\r\n" +
		"Body"
	appendCmd := client.Append("INBOX", int64(len(raw)), nil)
	if _, err := appendCmd.Write([]byte(raw)); err != nil {
		t.Fatalf("AppendCommand.Write() = %v", err)
	}
	if err := appendCmd.Close(); err != nil {
		t.Fatalf("AppendCommand.Close() = %v", err)
	}
	if _, err := appendCmd.Wait(); err != nil {
		t.Fatalf("AppendCommand.Wait() = %v", err)
	}

	messages, err := client.Fetch(imap.SeqSetNum(2), &imap.FetchOptions{Envelope: true}).Collect()
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(messages) != 1 || messages[0].Envelope == nil {
		t.Fatalf("got %v messages", len(messages))
	}

	wantTo := []imap.Address{
		{Mailbox: "group"},
		{Mailbox: "g1", Host: "d1.org"},
		{Mailbox: "g2", Host: "d2.org"},
		{},
	}
	if got := messages[0].Envelope.To; !reflect.DeepEqual(got, wantTo) {
		t.Errorf("To = %#v, want %#v", got, wantTo)
	}
}
