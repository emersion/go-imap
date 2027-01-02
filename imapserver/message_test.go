package imapserver

import (
	"bufio"
	"reflect"
	"strings"
	"testing"

	"github.com/emersion/go-message/textproto"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/internal/imapwire"
)

func TestExtractEnvelopeAddressGroups(t *testing.T) {
	tests := []struct {
		name string
		to   string
		want []imap.Address
	}{
		{
			name: "group with members",
			to:   "group: g1@d1.org, g2@d2.org;",
			want: []imap.Address{
				{Mailbox: "group"},
				{Mailbox: "g1", Host: "d1.org"},
				{Mailbox: "g2", Host: "d2.org"},
				{},
			},
		},
		{
			name: "empty group",
			to:   "group:;",
			want: []imap.Address{
				{Mailbox: "group"},
				{},
			},
		},
		{
			name: "group followed by mailbox",
			to:   "group: g1@d1.org;, other@example.org",
			want: []imap.Address{
				{Mailbox: "group"},
				{Mailbox: "g1", Host: "d1.org"},
				{},
				{Mailbox: "other", Host: "example.org"},
			},
		},
		{
			name: "quoted group name with colon",
			to:   `"My: Group": g1@d1.org;`,
			want: []imap.Address{
				{Mailbox: "My: Group"},
				{Mailbox: "g1", Host: "d1.org"},
				{},
			},
		},
		{
			name: "named member inside group",
			to:   "Team: Jane Doe <jane@example.org>;",
			want: []imap.Address{
				{Mailbox: "Team"},
				{Name: "Jane Doe", Mailbox: "jane", Host: "example.org"},
				{},
			},
		},
		{
			name: "escaped quote in group name",
			to:   `"a \"b\" c": g1@d1.org;`,
			want: []imap.Address{
				{Mailbox: `a "b" c`},
				{Mailbox: "g1", Host: "d1.org"},
				{},
			},
		},
		{
			name: "encoded-word group name",
			to:   "=?utf-8?q?M=C3=BCller?=: g1@d1.org;",
			want: []imap.Address{
				{Mailbox: "Müller"},
				{Mailbox: "g1", Host: "d1.org"},
				{},
			},
		},
		{
			name: "plain address list",
			to:   "Jane Doe <jane@example.org>, bob@example.org",
			want: []imap.Address{
				{Name: "Jane Doe", Mailbox: "jane", Host: "example.org"},
				{Mailbox: "bob", Host: "example.org"},
			},
		},
		{
			name: "comment with comma",
			to:   "jane@example.org (Doe, Jane), bob@example.org",
			want: []imap.Address{
				{Name: "Doe, Jane", Mailbox: "jane", Host: "example.org"},
				{Mailbox: "bob", Host: "example.org"},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			header := textproto.Header{}
			header.Set("To", test.to)
			got := ExtractEnvelope(header).To
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("To = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestWriteAddressListGroupMarkers(t *testing.T) {
	// A start of group marker must be encoded with a NIL host and the group
	// name as mailbox; an end of group marker with a NIL mailbox and host
	// (RFC 3501 section 7.4.2).
	l := []imap.Address{
		{Mailbox: "group"},
		{Mailbox: "g1", Host: "d1.org"},
		{},
	}

	var sb strings.Builder
	bw := bufio.NewWriter(&sb)
	enc := imapwire.NewEncoder(bw, imapwire.ConnSideServer)
	writeAddressList(enc, l)
	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}

	got := sb.String()
	want := `((NIL NIL "group" NIL) (NIL NIL "g1" "d1.org") (NIL NIL NIL NIL))`
	if got != want {
		t.Errorf("encoded address list = %q, want %q", got, want)
	}
}
