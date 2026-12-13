package imapwire_test

import (
	"bufio"
	"errors"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/internal/imapwire"
)

func newTestDecoder(s string) *imapwire.Decoder {
	return imapwire.NewDecoder(bufio.NewReader(strings.NewReader(s)), imapwire.ConnSideServer)
}

func expectDecoderExpectError(t *testing.T, dec *imapwire.Decoder) {
	t.Helper()
	err := dec.Err()
	if err == nil {
		t.Fatal("decoder has no error")
	}
	var decErr *imapwire.DecoderExpectError
	if !errors.As(err, &decErr) {
		t.Fatalf("decoder error is %T (%v), want *DecoderExpectError", err, err)
	}
}

func TestExpectNumSetInvalid(t *testing.T) {
	dec := newTestDecoder("abc\r\n")

	var numSet imap.NumSet
	if dec.ExpectNumSet(imapwire.NumKindSeq, &numSet) {
		t.Fatal("ExpectNumSet accepted an invalid sequence-set")
	}
	expectDecoderExpectError(t, dec)
}

func TestExpectMailboxInvalidUTF7(t *testing.T) {
	dec := newTestDecoder("&\r\n")

	var name string
	if dec.ExpectMailbox(&name) {
		t.Fatal("ExpectMailbox accepted a name that is not modified UTF-7")
	}
	expectDecoderExpectError(t, dec)
}

func TestNIL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
		// rest is the token left in the stream after the probe.
		rest       string
		restQuoted bool
	}{
		{
			name:  "NIL",
			input: "NIL)",
			want:  true,
			rest:  ")",
		},
		{
			name:  "NIL at end of input",
			input: "NIL",
			want:  true,
		},
		{
			name:  "atom sharing the NIL prefix",
			input: "NILLY ",
			want:  false,
			rest:  "NILLY",
		},
		{
			name:  "lowercase nil is an atom",
			input: "nil ",
			want:  false,
			rest:  "nil",
		},
		{
			name:       "quoted string",
			input:      `"x"`,
			want:       false,
			rest:       "x",
			restQuoted: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dec := newTestDecoder(tc.input)

			if got := dec.NIL(); got != tc.want {
				t.Errorf("NIL() = %v, want %v", got, tc.want)
			}
			if err := dec.Err(); err != nil {
				t.Fatalf("NIL() left the decoder in an error state: %v", err)
			}

			// A failed probe must not consume anything: callers fall back to
			// String/Atom on the same token.
			var rest string
			switch {
			case tc.rest == "":
			case tc.restQuoted:
				if !dec.String(&rest) {
					t.Fatalf("String after NIL(): %v", dec.Err())
				}
			case tc.want:
				if !dec.Special(')') {
					t.Fatalf("expected %q after NIL(): %v", tc.rest, dec.Err())
				}
				rest = ")"
			default:
				if !dec.Atom(&rest) {
					t.Fatalf("Atom after NIL(): %v", dec.Err())
				}
			}
			if tc.rest != "" && rest != tc.rest {
				t.Errorf("token after NIL() = %q, want %q", rest, tc.rest)
			}
		})
	}
}
