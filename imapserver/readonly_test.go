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
