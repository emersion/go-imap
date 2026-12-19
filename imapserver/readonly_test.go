package imapserver

import (
	"bufio"
	"errors"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/internal/imapwire"
)

type readOnlySession struct {
	Session
	expunged bool
	stored   bool
	moved    bool
}

func (s *readOnlySession) Expunge(w *ExpungeWriter, uids *imap.UIDSet) error {
	s.expunged = true
	return nil
}

func (s *readOnlySession) Store(w *FetchWriter, numSet imap.NumSet, flags *imap.StoreFlags, options *imap.StoreOptions) error {
	s.stored = true
	return nil
}

func (s *readOnlySession) Move(w *MoveWriter, numSet imap.NumSet, dest string) error {
	s.moved = true
	return nil
}

func testReadOnlyHandler(t *testing.T, input string, run func(*Conn, *imapwire.Decoder) error, called func(*readOnlySession) bool) {
	t.Helper()

	sess := &readOnlySession{}
	dec := imapwire.NewDecoder(bufio.NewReader(strings.NewReader(input)), imapwire.ConnSideServer)
	c := &Conn{state: imap.ConnStateSelected, readOnly: true, session: sess}

	err := run(c, dec)
	var imapErr *imap.Error
	if !errors.As(err, &imapErr) {
		t.Fatalf("handler returned %T (%v), want *imap.Error", err, err)
	}
	if imapErr.Type != imap.StatusResponseTypeNo {
		t.Errorf("error type = %q, want %q", imapErr.Type, imap.StatusResponseTypeNo)
	}
	if imapErr.Code != "READ-ONLY" {
		t.Errorf("error code = %q, want READ-ONLY", imapErr.Code)
	}
	if called(sess) {
		t.Error("session write method called in read-only mode")
	}
}

func TestReadOnlyRejectsWriteCommands(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		run    func(*Conn, *imapwire.Decoder) error
		called func(*readOnlySession) bool
	}{
		{
			name:  "EXPUNGE",
			input: "\r\n",
			run: func(c *Conn, dec *imapwire.Decoder) error {
				return c.handleExpunge(dec)
			},
			called: func(s *readOnlySession) bool { return s.expunged },
		},
		{
			name:  "UID EXPUNGE",
			input: " 1:*\r\n",
			run: func(c *Conn, dec *imapwire.Decoder) error {
				return c.handleUIDExpunge(dec)
			},
			called: func(s *readOnlySession) bool { return s.expunged },
		},
		{
			name:  "STORE",
			input: " 1 FLAGS (\\Seen)\r\n",
			run: func(c *Conn, dec *imapwire.Decoder) error {
				return c.handleStore(dec, NumKindSeq)
			},
			called: func(s *readOnlySession) bool { return s.stored },
		},
		{
			name:  "UID STORE",
			input: " 1 FLAGS (\\Seen)\r\n",
			run: func(c *Conn, dec *imapwire.Decoder) error {
				return c.handleStore(dec, NumKindUID)
			},
			called: func(s *readOnlySession) bool { return s.stored },
		},
		{
			name:  "MOVE",
			input: " 1 INBOX\r\n",
			run: func(c *Conn, dec *imapwire.Decoder) error {
				return c.handleMove(dec, NumKindSeq)
			},
			called: func(s *readOnlySession) bool { return s.moved },
		},
		{
			name:  "UID MOVE",
			input: " 1 INBOX\r\n",
			run: func(c *Conn, dec *imapwire.Decoder) error {
				return c.handleMove(dec, NumKindUID)
			},
			called: func(s *readOnlySession) bool { return s.moved },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testReadOnlyHandler(t, tc.input, tc.run, tc.called)
		})
	}
}

type readOnlyFetchSession struct {
	readOnlySession
	options *imap.FetchOptions
}

func (s *readOnlyFetchSession) Fetch(w *FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	s.options = options
	return nil
}

func TestReadOnlyFetchDoesNotSetSeen(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "BODY", input: " 1 BODY[]\r\n"},
		{name: "BODY TEXT", input: " 1 BODY[TEXT]\r\n"},
		{name: "RFC822", input: " 1 RFC822\r\n"},
		{name: "RFC822.TEXT", input: " 1 RFC822.TEXT\r\n"},
		{name: "BINARY", input: " 1 BINARY[1]\r\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess := &readOnlyFetchSession{}
			dec := imapwire.NewDecoder(bufio.NewReader(strings.NewReader(tc.input)), imapwire.ConnSideServer)
			c := &Conn{state: imap.ConnStateSelected, readOnly: true, session: sess}

			if err := c.handleFetch(dec, NumKindSeq); err != nil {
				t.Fatalf("handleFetch returned error: %v", err)
			}
			if sess.options == nil {
				t.Fatal("session.Fetch was not called")
			}
			if len(sess.options.BodySection) == 0 && len(sess.options.BinarySection) == 0 {
				t.Fatal("no body sections were parsed")
			}
			for _, bs := range sess.options.BodySection {
				if !bs.Peek {
					t.Error("body section is not marked as PEEK in read-only mode")
				}
			}
			for _, bs := range sess.options.BinarySection {
				if !bs.Peek {
					t.Error("binary section is not marked as PEEK in read-only mode")
				}
			}
		})
	}
}

func TestReadWriteFetchKeepsSeenUpdate(t *testing.T) {
	sess := &readOnlyFetchSession{}
	dec := imapwire.NewDecoder(bufio.NewReader(strings.NewReader(" 1 BODY[]\r\n")), imapwire.ConnSideServer)
	c := &Conn{state: imap.ConnStateSelected, session: sess}

	if err := c.handleFetch(dec, NumKindSeq); err != nil {
		t.Fatalf("handleFetch returned error: %v", err)
	}
	if sess.options == nil || len(sess.options.BodySection) != 1 {
		t.Fatal("expected one body section")
	}
	if sess.options.BodySection[0].Peek {
		t.Error("body section was marked as PEEK in read-write mode")
	}
}
