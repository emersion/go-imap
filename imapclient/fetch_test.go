package imapclient_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestFetch(t *testing.T) {
	client, server := newClientServerPair(t, imap.ConnStateSelected)
	defer client.Close()
	defer server.Close()

	seqSet := imap.SeqSetNum(1)
	bodySection := &imap.FetchItemBodySection{}
	fetchOptions := &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{bodySection},
	}
	messages, err := client.Fetch(seqSet, fetchOptions).Collect()
	if err != nil {
		t.Fatalf("failed to fetch first message: %v", err)
	} else if len(messages) != 1 {
		t.Fatalf("len(messages) = %v, want 1", len(messages))
	}

	msg := messages[0]
	if len(msg.BodySection) != 1 {
		t.Fatalf("len(msg.BodySection) = %v, want 1", len(msg.BodySection))
	}
	b := msg.FindBodySection(bodySection)
	if b == nil {
		t.Fatalf("FindBodySection() = nil")
	}
	body := strings.ReplaceAll(string(b), "\r\n", "\n")
	if body != simpleRawMessage {
		t.Errorf("body mismatch: got \n%v\n but want \n%v", body, simpleRawMessage)
	}
}

func TestFetchPartialOffsetEcho(t *testing.T) {
	client, server := newClientServerPair(t, imap.ConnStateSelected)
	defer client.Close()
	defer server.Close()

	const offset = int64(1)<<32 + 5

	bodySection := &imap.FetchItemBodySection{
		Partial: &imap.SectionPartial{Offset: offset, Size: 10},
	}
	messages, err := client.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{bodySection},
	}).Collect()
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(messages) != 1 || len(messages[0].BodySection) != 1 {
		t.Fatalf("got %v messages", len(messages))
	}

	got := messages[0].BodySection[0].Section.Partial
	if got == nil || got.Offset != offset {
		t.Errorf("echoed partial offset = %v, want %v", got, offset)
	}
	if messages[0].FindBodySection(bodySection) == nil {
		t.Errorf("FindBodySection() = nil, want the section the client asked for")
	}
}

func TestFetchBinarySectionSetsSeen(t *testing.T) {
	for _, peek := range []bool{false, true} {
		t.Run(fmt.Sprintf("peek=%v", peek), func(t *testing.T) {
			client, server := newClientServerPair(t, imap.ConnStateSelected)
			defer client.Close()
			defer server.Close()

			seqSet := imap.SeqSetNum(1)
			fetchOptions := &imap.FetchOptions{
				BinarySection: []*imap.FetchItemBinarySection{{Peek: peek}},
			}
			if _, err := client.Fetch(seqSet, fetchOptions).Collect(); err != nil {
				t.Fatalf("Fetch() = %v", err)
			}

			messages, err := client.Fetch(seqSet, &imap.FetchOptions{Flags: true}).Collect()
			if err != nil {
				t.Fatalf("Fetch() = %v", err)
			} else if len(messages) != 1 {
				t.Fatalf("len(messages) = %v, want 1", len(messages))
			}

			seen := false
			for _, flag := range messages[0].Flags {
				seen = seen || strings.EqualFold(string(flag), string(imap.FlagSeen))
			}
			if seen == peek {
				t.Errorf("\\Seen set = %v, want %v (flags: %v)", seen, !peek, messages[0].Flags)
			}
		})
	}
}
