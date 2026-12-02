package imapmemserver

import (
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
)

type (
	user    = User
	mailbox = MailboxView
)

// UserSession represents a session tied to a specific user.
//
// UserSession implements imapserver.Session. Typically, a UserSession pointer
// is embedded into a larger struct which overrides Login.
type UserSession struct {
	*user    // immutable
	*mailbox // may be nil
}

var errNoSuchQuotaRoot = &imap.Error{
	Type: imap.StatusResponseTypeNo,
	Code: imap.ResponseCodeNonExistent,
	Text: "No such quota root",
}

var (
	_ imapserver.SessionIMAP4rev2 = (*UserSession)(nil)
	_ imapserver.SessionQuotaSet  = (*UserSession)(nil)
)

// NewUserSession creates a new user session.
func NewUserSession(user *User) *UserSession {
	return &UserSession{user: user}
}

func (sess *UserSession) Close() error {
	if sess != nil && sess.mailbox != nil {
		sess.mailbox.Close()
	}
	return nil
}

func (sess *UserSession) Select(name string, options *imap.SelectOptions) (*imap.SelectData, error) {
	mbox, err := sess.user.mailbox(name)
	if err != nil {
		return nil, err
	}
	mbox.mutex.Lock()
	defer mbox.mutex.Unlock()
	sess.mailbox = mbox.NewView()
	return mbox.selectDataLocked(), nil
}

func (sess *UserSession) Unselect() error {
	sess.mailbox.Close()
	sess.mailbox = nil
	return nil
}

func (sess *UserSession) copyDestinationLocked(name string) (*Mailbox, error) {
	dest := sess.user.mailboxes[name]
	if dest == nil {
		return nil, errTryCreateMailbox
	}
	if sess.mailbox != nil && dest == sess.mailbox.Mailbox {
		return nil, &imap.Error{
			Type: imap.StatusResponseTypeNo,
			Text: "Source and destination mailboxes are identical",
		}
	}
	return dest, nil
}

func (sess *UserSession) Copy(numSet imap.NumSet, destName string) (*imap.CopyData, error) {
	sess.user.mutex.Lock()
	defer sess.user.mutex.Unlock()

	dest, err := sess.copyDestinationLocked(destName)
	if err != nil {
		return nil, err
	}

	sess.mailbox.mutex.Lock()
	defer sess.mailbox.mutex.Unlock()

	var messages []*message
	var size int64
	sess.mailbox.forEachLocked(numSet, func(seqNum uint32, msg *message) {
		messages = append(messages, msg)
		size += int64(len(msg.buf))
	})
	if err := sess.user.checkQuotaLocked(size, int64(len(messages)), sess.mailbox.Mailbox); err != nil {
		return nil, err
	}

	var sourceUIDs, destUIDs imap.UIDSet
	for _, msg := range messages {
		appendData := dest.copyMsg(msg)
		sourceUIDs.AddNum(msg.uid)
		destUIDs.AddNum(appendData.UID)
	}
	return &imap.CopyData{
		UIDValidity: dest.uidValidity,
		SourceUIDs:  sourceUIDs,
		DestUIDs:    destUIDs,
	}, nil
}

func (sess *UserSession) Move(w *imapserver.MoveWriter, numSet imap.NumSet, destName string) error {
	data, seqNums, err := sess.move(numSet, destName)
	if err != nil {
		return err
	}
	if err := w.WriteCopyData(data); err != nil {
		return err
	}
	for _, seqNum := range seqNums {
		if err := w.WriteExpunge(seqNum); err != nil {
			return err
		}
	}
	return nil
}

func (sess *UserSession) move(numSet imap.NumSet, destName string) (*imap.CopyData, []uint32, error) {
	// A move within the user's quota root doesn't increase usage. Serialize
	// it with quota checks so they only see the final usage.
	sess.user.mutex.Lock()
	defer sess.user.mutex.Unlock()

	dest, err := sess.copyDestinationLocked(destName)
	if err != nil {
		return nil, nil, err
	}

	sess.mailbox.mutex.Lock()
	defer sess.mailbox.mutex.Unlock()

	var sourceUIDs, destUIDs imap.UIDSet
	expunged := make(map[*message]struct{})
	sess.mailbox.forEachLocked(numSet, func(seqNum uint32, msg *message) {
		appendData := dest.copyMsg(msg)
		sourceUIDs.AddNum(msg.uid)
		destUIDs.AddNum(appendData.UID)
		expunged[msg] = struct{}{}
	})
	seqNums := sess.mailbox.expungeLocked(expunged)
	for i, seqNum := range seqNums {
		seqNums[i] = sess.mailbox.tracker.EncodeSeqNum(seqNum)
	}

	return &imap.CopyData{
		UIDValidity: dest.uidValidity,
		SourceUIDs:  sourceUIDs,
		DestUIDs:    destUIDs,
	}, seqNums, nil
}

func (sess *UserSession) Poll(w *imapserver.UpdateWriter, allowExpunge bool) error {
	if sess.mailbox == nil {
		return nil
	}
	return sess.mailbox.Poll(w, allowExpunge)
}

func (sess *UserSession) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	if sess.mailbox == nil {
		return nil // TODO
	}
	return sess.mailbox.Idle(w, stop)
}

// QuotaResourceTypes returns the supported quota resource types.
func (sess *UserSession) QuotaResourceTypes() []imap.QuotaResourceType {
	return []imap.QuotaResourceType{imap.QuotaResourceStorage, imap.QuotaResourceMessage}
}

// GetQuota returns the usage and limits for a quota root.
func (sess *UserSession) GetQuota(root string) (*imap.QuotaData, error) {
	if root != quotaRoot {
		return nil, errNoSuchQuotaRoot
	}

	sess.user.mutex.Lock()
	defer sess.user.mutex.Unlock()
	return sess.user.quotaLocked(), nil
}

// SetQuota replaces the user's quota limits, like User.SetQuota.
func (sess *UserSession) SetQuota(root string, limits map[imap.QuotaResourceType]int64) (*imap.QuotaData, error) {
	if root != quotaRoot {
		return nil, errNoSuchQuotaRoot
	}

	sess.user.mutex.Lock()
	defer sess.user.mutex.Unlock()
	sess.user.setQuotaLocked(limits)
	return sess.user.quotaLocked(), nil
}

// GetQuotaRoot returns the user's quota root for any mailbox.
func (sess *UserSession) GetQuotaRoot(_ string) ([]imap.QuotaData, error) {
	sess.user.mutex.Lock()
	defer sess.user.mutex.Unlock()
	return []imap.QuotaData{*sess.user.quotaLocked()}, nil
}
