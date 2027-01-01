package imapclient_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// noQuotaSession hides the QUOTA support of the wrapped session.
type noQuotaSession struct {
	imapserver.SessionIMAP4rev2
}

// quotaSession is a session with QUOTA support but without SETQUOTA.
type quotaSession interface {
	imapserver.SessionIMAP4rev2
	imapserver.SessionQuota
}

// readOnlyQuotaSession hides the SETQUOTA support of the wrapped session.
type readOnlyQuotaSession struct {
	quotaSession
}

type quotaSetSession interface {
	imapserver.SessionIMAP4rev2
	imapserver.SessionQuotaSet
}

type noQuotaResourcesSession struct {
	quotaSetSession
}

func (noQuotaResourcesSession) QuotaResourceTypes() []imap.QuotaResourceType {
	return nil
}

// missingDeletedStorageSession advertises QUOTA=RES-STORAGE but leaves
// DELETED-STORAGE out of its STATUS data.
type missingDeletedStorageSession struct {
	quotaSetSession
}

func (sess missingDeletedStorageSession) Status(mailbox string, options *imap.StatusOptions) (*imap.StatusData, error) {
	data, err := sess.quotaSetSession.Status(mailbox, options)
	if data != nil {
		data.DeletedStorage = nil
	}
	return data, err
}

// quotaMode is the QUOTA support of the session of newQuotaClientServerPair.
type quotaMode int

const (
	quotaNone quotaMode = iota // no imapserver.SessionQuota
	quotaNoResources
	quotaReadOnly // imapserver.SessionQuota only
	quotaSettable // imapserver.SessionQuotaSet
	quotaMissingDeletedStorage
)

// newQuotaClientServerPair returns a logged in client for a user with the
// given quota limits and one message in INBOX.
func newQuotaClientServerPair(t *testing.T, limits map[imap.QuotaResourceType]int64, mode quotaMode) *imapclient.Client {
	memServer := imapmemserver.New()
	user := imapmemserver.NewUser(testUsername, testPassword)
	user.Create("INBOX", nil)
	user.SetQuota(limits)
	memServer.AddUser(user)

	conn, server := newMemServerConn(t, func() imapserver.Session {
		sess := memServer.NewSession()
		switch mode {
		case quotaNone:
			return noQuotaSession{sess.(imapserver.SessionIMAP4rev2)}
		case quotaNoResources:
			return noQuotaResourcesSession{sess.(quotaSetSession)}
		case quotaReadOnly:
			return readOnlyQuotaSession{sess.(quotaSession)}
		case quotaMissingDeletedStorage:
			return missingDeletedStorageSession{sess.(quotaSetSession)}
		}
		return sess
	})
	t.Cleanup(func() { server.Close() })

	client := imapclient.New(conn, nil)
	t.Cleanup(func() { client.Close() })

	if err := client.Login(testUsername, testPassword).Wait(); err != nil {
		t.Fatalf("Login().Wait() = %v", err)
	}
	if err := appendQuotaMessage(t, client, "INBOX", simpleRawMessage); err != nil {
		t.Fatalf("AppendCommand.Wait() = %v", err)
	}

	return client
}

func appendQuotaMessage(t *testing.T, client *imapclient.Client, mailbox, message string) error {
	t.Helper()
	cmd := client.Append(mailbox, int64(len(message)), nil)
	if _, err := io.WriteString(cmd, message); err != nil {
		t.Fatalf("AppendCommand.Write() = %v", err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatalf("AppendCommand.Close() = %v", err)
	}
	_, err := cmd.Wait()
	return err
}

var testQuotaLimits = map[imap.QuotaResourceType]int64{
	imap.QuotaResourceStorage: 1024,
	imap.QuotaResourceMessage: 100,
}

// testQuotaData is the quota of a user with testQuotaLimits and one message.
var testQuotaData = imap.QuotaData{
	Root: "",
	Resources: map[imap.QuotaResourceType]imap.QuotaResourceData{
		imap.QuotaResourceStorage: {Usage: 1, Limit: 1024},
		imap.QuotaResourceMessage: {Usage: 1, Limit: 100},
	},
}

func wantIMAPError(t *testing.T, err error, typ imap.StatusResponseType, code imap.ResponseCode) {
	t.Helper()
	var imapErr *imap.Error
	if !errors.As(err, &imapErr) {
		t.Fatalf("got error %v, want IMAP error", err)
	}
	if imapErr.Type != typ || imapErr.Code != code {
		t.Errorf("got %v [%v], want %v [%v]", imapErr.Type, imapErr.Code, typ, code)
	}
}

func TestQuota_capability(t *testing.T) {
	tests := []struct {
		name         string
		mode         quotaMode
		wantQuota    bool
		wantQuotaSet bool
		wantTypes    []imap.QuotaResourceType
	}{
		{
			name:         "SessionQuotaSet",
			mode:         quotaSettable,
			wantQuota:    true,
			wantQuotaSet: true,
			wantTypes:    []imap.QuotaResourceType{imap.QuotaResourceMessage, imap.QuotaResourceStorage}, // sorted
		},
		{
			name:      "SessionQuota",
			mode:      quotaReadOnly,
			wantQuota: true,
			wantTypes: []imap.QuotaResourceType{imap.QuotaResourceMessage, imap.QuotaResourceStorage}, // sorted
		},
		{
			name: "no SessionQuota",
			mode: quotaNone,
		},
		{
			name: "SessionQuotaSet without resource types",
			mode: quotaNoResources,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := newQuotaClientServerPair(t, testQuotaLimits, tc.mode)

			caps := client.Caps()
			if got := caps.Has(imap.CapQuota); got != tc.wantQuota {
				t.Errorf("Caps().Has(QUOTA) = %v, want %v", got, tc.wantQuota)
			}
			if got := caps.Has(imap.CapQuotaSet); got != tc.wantQuotaSet {
				t.Errorf("Caps().Has(QUOTASET) = %v, want %v", got, tc.wantQuotaSet)
			}
			got := caps.QuotaResourceTypes()
			sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
			if !reflect.DeepEqual(got, tc.wantTypes) {
				t.Errorf("Caps().QuotaResourceTypes() = %v, want %v", got, tc.wantTypes)
			}

			if !tc.wantQuota {
				_, err := client.GetQuota("").Wait()
				wantIMAPError(t, err, imap.StatusResponseTypeBad, imap.ResponseCodeClientBug)
				_, err = client.GetQuotaRoot("INBOX").Wait()
				wantIMAPError(t, err, imap.StatusResponseTypeBad, imap.ResponseCodeClientBug)
				err = client.SetQuota("", nil).Wait()
				wantIMAPError(t, err, imap.StatusResponseTypeBad, imap.ResponseCodeClientBug)
			}
		})
	}
}

func TestGetQuotaRoot(t *testing.T) {
	client := newQuotaClientServerPair(t, testQuotaLimits, quotaSettable)

	if err := client.Create("Quota Folder", nil).Wait(); err != nil {
		t.Fatalf("Create() = %v", err)
	}

	for _, mailbox := range []string{"INBOX", "Quota Folder", "Nonexistent"} {
		t.Run(mailbox, func(t *testing.T) {
			data, err := client.GetQuotaRoot(mailbox).Wait()
			if err != nil {
				t.Fatalf("GetQuotaRoot() = %v", err)
			}
			want := []imapclient.QuotaData{testQuotaData}
			if !reflect.DeepEqual(data, want) {
				t.Errorf("GetQuotaRoot() = %v, want %v", data, want)
			}
		})
	}
}

func TestGetQuota(t *testing.T) {
	client := newQuotaClientServerPair(t, testQuotaLimits, quotaSettable)

	data, err := client.GetQuota("").Wait()
	if err != nil {
		t.Fatalf("GetQuota() = %v", err)
	}
	if !reflect.DeepEqual(data, &testQuotaData) {
		t.Errorf("GetQuota() = %v, want %v", data, &testQuotaData)
	}

	_, err = client.GetQuota("Unknown root").Wait()
	wantIMAPError(t, err, imap.StatusResponseTypeNo, imap.ResponseCodeNonExistent)
}

func TestQuota_unlimited(t *testing.T) {
	t.Run("one resource limited", func(t *testing.T) {
		client := newQuotaClientServerPair(t, map[imap.QuotaResourceType]int64{
			imap.QuotaResourceStorage: 1024,
		}, quotaSettable)

		want := &imap.QuotaData{
			Root: "",
			Resources: map[imap.QuotaResourceType]imap.QuotaResourceData{
				imap.QuotaResourceStorage: {Usage: 1, Limit: 1024},
			},
		}

		data, err := client.GetQuota("").Wait()
		if err != nil {
			t.Fatalf("GetQuota() = %v", err)
		}
		if !reflect.DeepEqual(data, want) {
			t.Errorf("GetQuota() = %v, want %v", data, want)
		}

		l, err := client.GetQuotaRoot("INBOX").Wait()
		if err != nil {
			t.Fatalf("GetQuotaRoot() = %v", err)
		}
		if len(l) != 1 || !reflect.DeepEqual(&l[0], want) {
			t.Errorf("GetQuotaRoot() = %v, want [%v]", l, want)
		}
	})

	t.Run("no resource limited", func(t *testing.T) {
		client := newQuotaClientServerPair(t, nil, quotaSettable)

		l, err := client.GetQuotaRoot("INBOX").Wait()
		if err != nil {
			t.Fatalf("GetQuotaRoot() = %v", err)
		}
		want := imap.QuotaData{Root: "", Resources: map[imap.QuotaResourceType]imap.QuotaResourceData{}}
		if !reflect.DeepEqual(l, []imap.QuotaData{want}) {
			t.Errorf("GetQuotaRoot() = %v, want [%v]", l, want)
		}

		data, err := client.GetQuota("").Wait()
		if err != nil || !reflect.DeepEqual(data, &want) {
			t.Errorf("GetQuota() = %v, %v, want %v", data, err, &want)
		}
	})
}

func TestSetQuota(t *testing.T) {
	client := newQuotaClientServerPair(t, testQuotaLimits, quotaSettable)

	// Limits not listed are removed
	limits := map[imap.QuotaResourceType]int64{imap.QuotaResourceStorage: 2048}
	if err := client.SetQuota("", limits).Wait(); err != nil {
		t.Fatalf("SetQuota() = %v", err)
	}
	want := &imap.QuotaData{
		Root: "",
		Resources: map[imap.QuotaResourceType]imap.QuotaResourceData{
			imap.QuotaResourceStorage: {Usage: 1, Limit: 2048},
		},
	}
	data, err := client.GetQuota("").Wait()
	if err != nil {
		t.Fatalf("GetQuota() = %v", err)
	}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("GetQuota() = %v, want %v", data, want)
	}

	// Removing every limit leaves the existing root with no limits
	if err := client.SetQuota("", nil).Wait(); err != nil {
		t.Fatalf("SetQuota() with no limit = %v", err)
	}
	data, err = client.GetQuota("").Wait()
	if err != nil || data == nil || data.Root != "" || len(data.Resources) != 0 {
		t.Errorf("GetQuota() = %v, %v, want quota root with no resources", data, err)
	}

	// Limits can be set again on the same root
	if err := client.SetQuota("", testQuotaLimits).Wait(); err != nil {
		t.Fatalf("SetQuota() = %v", err)
	}
	data, err = client.GetQuota("").Wait()
	if err != nil {
		t.Fatalf("GetQuota() = %v", err)
	}
	if !reflect.DeepEqual(data, &testQuotaData) {
		t.Errorf("GetQuota() = %v, want %v", data, &testQuotaData)
	}
}

func TestSetQuota_refused(t *testing.T) {
	tests := []struct {
		name     string
		mode     quotaMode
		root     string
		limits   map[imap.QuotaResourceType]int64
		wantType imap.StatusResponseType
		wantCode imap.ResponseCode
	}{
		{
			name:     "no SessionQuotaSet",
			mode:     quotaReadOnly,
			limits:   map[imap.QuotaResourceType]int64{imap.QuotaResourceStorage: 2048},
			wantType: imap.StatusResponseTypeNo,
			wantCode: imap.ResponseCodeNoPerm,
		},
		{
			// A non-ASCII root is sent as a literal
			name:     "no SessionQuotaSet, literal root",
			mode:     quotaReadOnly,
			root:     "Kvóta",
			limits:   map[imap.QuotaResourceType]int64{imap.QuotaResourceStorage: 2048},
			wantType: imap.StatusResponseTypeNo,
			wantCode: imap.ResponseCodeNoPerm,
		},
		{
			name:     "unknown root",
			mode:     quotaSettable,
			root:     "Kvóta",
			limits:   map[imap.QuotaResourceType]int64{imap.QuotaResourceStorage: 2048},
			wantType: imap.StatusResponseTypeNo,
			wantCode: imap.ResponseCodeNonExistent,
		},
		{
			name:     "unsupported resource",
			mode:     quotaSettable,
			limits:   map[imap.QuotaResourceType]int64{imap.QuotaResourceStorage: 2048, imap.QuotaResourceMailbox: 10},
			wantType: imap.StatusResponseTypeNo,
		},
		{
			name:     "no SessionQuota",
			mode:     quotaNone,
			limits:   map[imap.QuotaResourceType]int64{imap.QuotaResourceStorage: 2048},
			wantType: imap.StatusResponseTypeBad,
			wantCode: imap.ResponseCodeClientBug,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := newQuotaClientServerPair(t, testQuotaLimits, tc.mode)

			err := client.SetQuota(tc.root, tc.limits).Wait()
			wantIMAPError(t, err, tc.wantType, tc.wantCode)

			if tc.mode == quotaNone {
				return
			}
			// The connection is still usable and the quota is unchanged
			data, err := client.GetQuota("").Wait()
			if err != nil {
				t.Fatalf("GetQuota() = %v", err)
			}
			if !reflect.DeepEqual(data, &testQuotaData) {
				t.Errorf("GetQuota() = %v, want %v", data, &testQuotaData)
			}
		})
	}
}

func TestSetQuota_notAuthenticated(t *testing.T) {
	client, server := newClientServerPair(t, imap.ConnStateNotAuthenticated)
	defer client.Close()
	defer server.Close()

	err := client.SetQuota("", map[imap.QuotaResourceType]int64{imap.QuotaResourceStorage: 1}).Wait()
	wantIMAPError(t, err, imap.StatusResponseTypeBad, imap.ResponseCodeClientBug)

	// The connection is not closed, unlike after an unknown command
	if err := client.Login(testUsername, testPassword).Wait(); err != nil {
		t.Errorf("Login().Wait() = %v", err)
	}
}

// TestQuota_literal sends GETQUOTAROOT and SETQUOTA with synchronizing
// literals, which imapclient doesn't use for these commands, and checks the
// raw SETQUOTA responses.
func TestQuota_literal(t *testing.T) {
	memServer := imapmemserver.New()
	user := imapmemserver.NewUser(testUsername, testPassword)
	user.Create("INBOX", nil)
	user.Create("Quota Folder", nil)
	user.SetQuota(testQuotaLimits)
	memServer.AddUser(user)

	conn, server := newMemServerConn(t, memServer.NewSession)
	defer server.Close()
	defer conn.Close()

	br := bufio.NewReader(conn)
	readLine := func() string {
		t.Helper()
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("ReadString() = %v", err)
		}
		return strings.TrimRight(line, "\r\n")
	}
	write := func(s string) {
		t.Helper()
		if _, err := io.WriteString(conn, s); err != nil {
			t.Fatalf("WriteString() = %v", err)
		}
	}
	// readResponse reads lines until the tagged response, and returns them
	readResponse := func(tag string) []string {
		t.Helper()
		var lines []string
		for {
			line := readLine()
			lines = append(lines, line)
			if strings.HasPrefix(line, tag+" ") {
				return lines
			}
		}
	}
	sendLiteral := func(prefix, lit, suffix string) {
		t.Helper()
		write(fmt.Sprintf("%v{%v}\r\n", prefix, len(lit)))
		if line := readLine(); !strings.HasPrefix(line, "+ ") {
			t.Fatalf("got %q, want continuation request", line)
		}
		write(lit + suffix + "\r\n")
	}

	readLine() // greeting
	write("A1 LOGIN " + testUsername + " " + testPassword + "\r\n")
	if lines := readResponse("A1"); !strings.HasPrefix(lines[len(lines)-1], "A1 OK") {
		t.Fatalf("LOGIN failed: %q", lines)
	}

	sendLiteral("A2 GETQUOTAROOT ", "Quota Folder", "")
	want := []string{
		`* QUOTAROOT "Quota Folder" ""`,
		`* QUOTA "" (STORAGE 0 1024 MESSAGE 0 100)`,
		"A2 OK GETQUOTAROOT completed",
	}
	if got := readResponse("A2"); !reflect.DeepEqual(got, want) {
		t.Errorf("GETQUOTAROOT response = %q, want %q", got, want)
	}

	sendLiteral("A3 SETQUOTA ", "root", " (STORAGE 1)")
	if got := readResponse("A3"); !strings.HasPrefix(got[len(got)-1], "A3 NO [NONEXISTENT]") {
		t.Errorf("SETQUOTA response = %q, want NO [NONEXISTENT]", got)
	}

	// Resource names are case-insensitive, and the new limits are sent in an
	// untagged QUOTA response
	write("A4 SETQUOTA \"\" (storage 2048)\r\n")
	want = []string{
		`* QUOTA "" (STORAGE 0 2048)`,
		"A4 OK SETQUOTA completed",
	}
	if got := readResponse("A4"); !reflect.DeepEqual(got, want) {
		t.Errorf("SETQUOTA response = %q, want %q", got, want)
	}

	write("A5 SETQUOTA \"\" (STORAGE 1 storage 2)\r\n")
	if got := readResponse("A5"); len(got) != 1 || !strings.HasPrefix(got[0], "A5 BAD ") {
		t.Errorf("SETQUOTA with a duplicate resource = %q, want BAD", got)
	}

	// An empty list reports a quota root with no resource limits.
	write("A6 SETQUOTA \"\" ()\r\n")
	want = []string{`* QUOTA "" ()`, "A6 OK SETQUOTA completed"}
	if got := readResponse("A6"); !reflect.DeepEqual(got, want) {
		t.Errorf("SETQUOTA with no limit = %q, want %q", got, want)
	}

	// The connection is still in sync
	write("A7 NOOP\r\n")
	if got := readResponse("A7"); !strings.HasPrefix(got[len(got)-1], "A7 OK") {
		t.Errorf("NOOP response = %q, want OK", got)
	}
}

func TestQuotaDeletedStorage(t *testing.T) {
	client := newQuotaClientServerPair(t, testQuotaLimits, quotaSettable)
	options := &imap.StatusOptions{NumDeleted: true, DeletedStorage: true}
	checkStatus := func(wantNum uint32, wantSize int64) {
		t.Helper()
		data, err := client.Status("INBOX", options).Wait()
		if err != nil {
			t.Fatalf("STATUS (DELETED DELETED-STORAGE) failed: %v", err)
		}
		if data.NumDeleted == nil || *data.NumDeleted != wantNum {
			t.Errorf("STATUS = %+v, want %d deleted messages", data, wantNum)
		}
		if data.DeletedStorage == nil || *data.DeletedStorage != wantSize {
			t.Errorf("STATUS = %+v, want %d deleted storage units", data, wantSize)
		}
	}

	checkStatus(0, 0)
	if err := appendQuotaMessage(t, client, "INBOX", "keep this message"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Select("INBOX", nil).Wait(); err != nil {
		t.Fatalf("Select INBOX before marking a message deleted: %v", err)
	}
	if err := client.Store(imap.SeqSetNum(1), &imap.StoreFlags{
		Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}, Silent: true,
	}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	// DELETED-STORAGE is in units of 1024 octets, rounded up, like STORAGE
	checkStatus(1, 1)
}

func TestQuotaDeletedStorageNotAdvertised(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode quotaMode
	}{
		{"no SessionQuota", quotaNone},
		{"no resource types", quotaNoResources},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newQuotaClientServerPair(t, testQuotaLimits, tc.mode)
			options := &imap.StatusOptions{DeletedStorage: true}

			_, err := client.Status("INBOX", options).Wait()
			wantIMAPError(t, err, imap.StatusResponseTypeBad, "")

			_, err = client.List("", "INBOX", &imap.ListOptions{ReturnStatus: options}).Collect()
			wantIMAPError(t, err, imap.StatusResponseTypeBad, "")

			// The connection is still usable
			if err := client.Noop().Wait(); err != nil {
				t.Fatalf("NOOP after refused STATUS: %v", err)
			}
		})
	}
}

func TestQuotaStatusMissingItem(t *testing.T) {
	client := newQuotaClientServerPair(t, testQuotaLimits, quotaMissingDeletedStorage)

	_, err := client.Status("INBOX", &imap.StatusOptions{NumMessages: true, DeletedStorage: true}).Wait()
	wantIMAPError(t, err, imap.StatusResponseTypeNo, imap.ResponseCodeServerBug)

	// The server did not panic and the connection is still usable
	data, err := client.Status("INBOX", &imap.StatusOptions{NumMessages: true}).Wait()
	if err != nil {
		t.Fatalf("STATUS (MESSAGES) after the failed STATUS: %v", err)
	}
	if data.NumMessages == nil || *data.NumMessages != 1 {
		t.Errorf("STATUS = %+v, want 1 message", data)
	}
}

func TestQuotaEnforcement(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resource imap.QuotaResourceType
		limit    int64
		second   string
	}{
		{"message limit", imap.QuotaResourceMessage, 3, simpleRawMessage},
		{"storage limit", imap.QuotaResourceStorage, 1, strings.Repeat("x", 1024-len(simpleRawMessage))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newQuotaClientServerPair(t, map[imap.QuotaResourceType]int64{tc.resource: tc.limit}, quotaSettable)
			if err := client.Create("Archive", nil).Wait(); err != nil {
				t.Fatal(err)
			}
			if err := appendQuotaMessage(t, client, "INBOX", tc.second); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Select("INBOX", nil).Wait(); err != nil {
				t.Fatal(err)
			}

			// A two-message copy would exceed the limit. Neither message is copied.
			_, err := client.Copy(imap.SeqSetNum(1, 2), "Archive").Wait()
			wantIMAPError(t, err, imap.StatusResponseTypeNo, imap.ResponseCodeOverQuota)
			data, err := client.Status("Archive", &imap.StatusOptions{NumMessages: true, UIDNext: true}).Wait()
			if err != nil {
				t.Fatal(err)
			}
			if data.NumMessages == nil || *data.NumMessages != 0 || data.UIDNext != 1 {
				t.Errorf("STATUS Archive = %+v, want 0 messages and UIDNEXT 1", data)
			}

			if tc.resource == imap.QuotaResourceMessage {
				if _, err := client.Copy(imap.SeqSetNum(1), "Archive").Wait(); err != nil {
					t.Fatalf("Copy() within quota: %v", err)
				}
			}
			err = appendQuotaMessage(t, client, "INBOX", "x")
			wantIMAPError(t, err, imap.StatusResponseTypeNo, imap.ResponseCodeOverQuota)

			// A move within the same quota root uses no additional quota.
			if _, err := client.Move(imap.SeqSetNum(1), "Archive").Wait(); err != nil {
				t.Fatalf("Move() at quota limit: %v", err)
			}
			quota, err := client.GetQuota("").Wait()
			if err != nil {
				t.Fatal(err)
			}
			if got := quota.Resources[tc.resource].Usage; got != tc.limit {
				t.Errorf("quota usage = %d, want %d", got, tc.limit)
			}
		})
	}
}

func TestQuotaConcurrentAppend(t *testing.T) {
	user := imapmemserver.NewUser(testUsername, testPassword)
	mailboxes := []string{"INBOX", "Archive"}
	for _, mailbox := range mailboxes {
		if err := user.Create(mailbox, nil); err != nil {
			t.Fatal(err)
		}
	}
	user.SetQuota(map[imap.QuotaResourceType]int64{imap.QuotaResourceMessage: 1})

	start := make(chan struct{})
	results := make(chan error, len(mailboxes))
	for _, mailbox := range mailboxes {
		go func(mailbox string) {
			<-start
			_, err := user.Append(mailbox, strings.NewReader(simpleRawMessage), &imap.AppendOptions{})
			results <- err
		}(mailbox)
	}
	close(start)

	var succeeded int
	for range mailboxes {
		if err := <-results; err == nil {
			succeeded++
		} else {
			wantIMAPError(t, err, imap.StatusResponseTypeNo, imap.ResponseCodeOverQuota)
		}
	}
	if succeeded != 1 {
		t.Errorf("%d concurrent APPENDs succeeded, want 1", succeeded)
	}
}
