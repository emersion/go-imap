package imapclient_test

import (
	"bufio"
	"net"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"
)

// TestGetMetadata_optionsBeforeMailbox checks the order RFC 5464 section 5 gives:
// GETMETADATA [SP options] SP mailbox SP entries (errata 2785 and 2786 correct the
// examples in section 4.2 that put the options after the mailbox).
func TestGetMetadata_optionsBeforeMailbox(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()

	client := imapclient.New(clientConn, nil)
	defer client.Close()

	written := make(chan string, 1)
	go func() {
		if _, err := serverConn.Write([]byte("* OK [CAPABILITY IMAP4rev1 METADATA] ready\r\n")); err != nil {
			return
		}
		line, err := bufio.NewReader(serverConn).ReadString('\n')
		if err != nil {
			return
		}
		written <- line
		tag, _, _ := strings.Cut(line, " ")
		serverConn.Write([]byte(tag + " OK GETMETADATA completed\r\n"))
	}()

	maxSize := uint32(1024)
	options := &imapclient.GetMetadataOptions{MaxSize: &maxSize, Depth: imapclient.GetMetadataDepthInfinity}
	if _, err := client.GetMetadata("INBOX", []string{"/private/comment"}, options).Wait(); err != nil {
		t.Fatalf("GetMetadata() = %v", err)
	}

	line := strings.TrimRight(<-written, "\r\n")
	_, command, _ := strings.Cut(line, " ")
	want := `GETMETADATA (MAXSIZE 1024 DEPTH infinity) INBOX ("/private/comment")`
	if command != want {
		t.Errorf("command = %q, want %q", command, want)
	}
}
