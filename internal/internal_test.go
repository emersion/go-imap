package internal_test

import (
	"bufio"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2/internal"
	"github.com/emersion/go-imap/v2/internal/imapwire"
)

func newFlagDecoder(s string) *imapwire.Decoder {
	return imapwire.NewDecoder(bufio.NewReader(strings.NewReader(s)), imapwire.ConnSideServer)
}

func TestExpectFlagListBracketedKeyword(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"system flags", `(\Seen \Deleted)`, []string{`\Seen`, `\Deleted`}},
		{"keyword", `(\Seen $Junk $Forwarded)`, []string{`\Seen`, "$Junk", "$Forwarded"}},
		// Cyrus IMAP 2.4 returns keywords such as "[label]", which contain the
		// atom-special ']'. See https://github.com/emersion/go-imap/issues/801
		{"bracketed keyword", `(\Seen [label])`, []string{`\Seen`, "[label]"}},
		{"bracketed keyword with wildcard", `(\Seen [label] \*)`, []string{`\Seen`, "[label]", `\*`}},
		{"bracketed keyword first", `([label] \Seen)`, []string{"[label]", `\Seen`}},
		{"bracketed keyword with inner bracket", `([x[1]])`, []string{"[x[1]]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dec := newFlagDecoder(tt.in)
			flags, err := internal.ExpectFlagList(dec)
			if err != nil {
				t.Fatalf("ExpectFlagList(%q): %v", tt.in, err)
			}
			if len(flags) != len(tt.want) {
				t.Fatalf("ExpectFlagList(%q) = %v, want %v", tt.in, flags, tt.want)
			}
			for i := range tt.want {
				if string(flags[i]) != tt.want[i] {
					t.Errorf("flag %d = %q, want %q", i, flags[i], tt.want[i])
				}
			}
			if !dec.EOF() {
				t.Errorf("ExpectFlagList(%q) left input unread", tt.in)
			}
		})
	}
}
