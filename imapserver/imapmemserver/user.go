package imapmemserver

import (
	"bytes"
	"crypto/subtle"
	"sort"
	"strings"
	"sync"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
)

const mailboxDelim rune = '/'

// quotaRoot is the name of the quota root of a user.
const quotaRoot = ""

var (
	errTryCreateMailbox = &imap.Error{
		Type: imap.StatusResponseTypeNo,
		Code: imap.ResponseCodeTryCreate,
		Text: "No such mailbox",
	}
	errQuotaExceeded = &imap.Error{
		Type: imap.StatusResponseTypeNo,
		Code: imap.ResponseCodeOverQuota,
		Text: "Quota limit exceeded",
	}
)

type User struct {
	username, password string

	mutex           sync.Mutex
	mailboxes       map[string]*Mailbox
	prevUidValidity uint32
	quotaLimits     map[imap.QuotaResourceType]int64
}

func NewUser(username, password string) *User {
	return &User{
		username:  username,
		password:  password,
		mailboxes: make(map[string]*Mailbox),
	}
}

func (u *User) Login(username, password string) error {
	if username != u.username {
		return imapserver.ErrAuthFailed
	}
	if subtle.ConstantTimeCompare([]byte(password), []byte(u.password)) != 1 {
		return imapserver.ErrAuthFailed
	}
	return nil
}

// SetQuota sets the quota limits for the user. Only the STORAGE (in units of
// 1024 octets) and MESSAGE resources are supported, others are ignored.
// Resources missing from limits have no limit.
func (u *User) SetQuota(limits map[imap.QuotaResourceType]int64) {
	u.mutex.Lock()
	defer u.mutex.Unlock()
	u.setQuotaLocked(limits)
}

func (u *User) setQuotaLocked(limits map[imap.QuotaResourceType]int64) {
	l := make(map[imap.QuotaResourceType]int64)
	for typ, limit := range limits {
		switch typ {
		case imap.QuotaResourceStorage, imap.QuotaResourceMessage:
			l[typ] = limit
		}
	}

	u.quotaLimits = l
}

// quotaUsageLocked counts usage across the user's mailboxes. If lockedMailbox
// is non-nil, the caller already holds that mailbox's lock.
func (u *User) quotaUsageLocked(lockedMailbox *Mailbox) (size, num int64) {
	for _, mbox := range u.mailboxes {
		if mbox != lockedMailbox {
			mbox.mutex.Lock()
		}
		size += mbox.sizeLocked()
		num += int64(len(mbox.l))
		if mbox != lockedMailbox {
			mbox.mutex.Unlock()
		}
	}
	return size, num
}

func quotaStorageUnits(size int64) int64 {
	units := size / 1024
	if size%1024 != 0 {
		units++
	}
	return units
}

func (u *User) quotaLocked() *imap.QuotaData {
	data := &imap.QuotaData{
		Root:      quotaRoot,
		Resources: make(map[imap.QuotaResourceType]imap.QuotaResourceData),
	}
	if len(u.quotaLimits) == 0 {
		return data
	}

	size, num := u.quotaUsageLocked(nil)
	usage := map[imap.QuotaResourceType]int64{
		imap.QuotaResourceStorage: quotaStorageUnits(size),
		imap.QuotaResourceMessage: num,
	}
	for typ, limit := range u.quotaLimits {
		data.Resources[typ] = imap.QuotaResourceData{Usage: usage[typ], Limit: limit}
	}
	return data
}

// checkQuotaLocked checks the projected usage before adding messages. The user
// mutex serializes quota updates and all operations that can add messages.
func (u *User) checkQuotaLocked(addedSize, addedMessages int64, lockedMailbox *Mailbox) error {
	if len(u.quotaLimits) == 0 || addedMessages == 0 {
		return nil
	}

	size, num := u.quotaUsageLocked(lockedMailbox)
	storageLimit, storageLimited := u.quotaLimits[imap.QuotaResourceStorage]
	messageLimit, messageLimited := u.quotaLimits[imap.QuotaResourceMessage]
	if (storageLimited && quotaStorageUnits(size+addedSize) > storageLimit) ||
		(messageLimited && num+addedMessages > messageLimit) {
		return errQuotaExceeded
	}
	return nil
}

func (u *User) mailboxLocked(name string) (*Mailbox, error) {
	mbox := u.mailboxes[name]
	if mbox == nil {
		return nil, &imap.Error{
			Type: imap.StatusResponseTypeNo,
			Code: imap.ResponseCodeNonExistent,
			Text: "No such mailbox",
		}
	}
	return mbox, nil
}

func (u *User) mailbox(name string) (*Mailbox, error) {
	u.mutex.Lock()
	defer u.mutex.Unlock()
	return u.mailboxLocked(name)
}

func (u *User) Status(name string, options *imap.StatusOptions) (*imap.StatusData, error) {
	mbox, err := u.mailbox(name)
	if err != nil {
		return nil, err
	}
	return mbox.StatusData(options), nil
}

func (u *User) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	u.mutex.Lock()
	defer u.mutex.Unlock()

	// TODO: fail if ref doesn't exist

	if len(patterns) == 0 {
		return w.WriteList(&imap.ListData{
			Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect},
			Delim: mailboxDelim,
		})
	}

	var l []imap.ListData
	for name, mbox := range u.mailboxes {
		match := false
		for _, pattern := range patterns {
			match = imapserver.MatchList(name, mailboxDelim, ref, pattern)
			if match {
				break
			}
		}
		if !match {
			continue
		}

		data := mbox.list(options)
		if data != nil {
			l = append(l, *data)
		}
	}

	sort.Slice(l, func(i, j int) bool {
		return l[i].Mailbox < l[j].Mailbox
	})

	for _, data := range l {
		if err := w.WriteList(&data); err != nil {
			return err
		}
	}

	return nil
}

func (u *User) Append(mailbox string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	mbox, err := u.mailbox(mailbox)
	if err != nil {
		return nil, errTryCreateMailbox
	}

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		return nil, err
	}

	u.mutex.Lock()
	defer u.mutex.Unlock()
	if u.mailboxes[mailbox] != mbox {
		return nil, errTryCreateMailbox
	}
	if err := u.checkQuotaLocked(int64(buf.Len()), 1, nil); err != nil {
		return nil, err
	}
	return mbox.appendBytes(buf.Bytes(), options), nil
}

func (u *User) Create(name string, options *imap.CreateOptions) error {
	u.mutex.Lock()
	defer u.mutex.Unlock()

	name = strings.TrimRight(name, string(mailboxDelim))

	if u.mailboxes[name] != nil {
		return &imap.Error{
			Type: imap.StatusResponseTypeNo,
			Code: imap.ResponseCodeAlreadyExists,
			Text: "Mailbox already exists",
		}
	}

	// UIDVALIDITY must change if a mailbox is deleted and re-created with the
	// same name.
	u.prevUidValidity++
	u.mailboxes[name] = NewMailbox(name, u.prevUidValidity)
	return nil
}

func (u *User) Delete(name string) error {
	u.mutex.Lock()
	defer u.mutex.Unlock()

	if _, err := u.mailboxLocked(name); err != nil {
		return err
	}

	delete(u.mailboxes, name)
	return nil
}

func (u *User) Rename(oldName, newName string, options *imap.RenameOptions) error {
	u.mutex.Lock()
	defer u.mutex.Unlock()

	newName = strings.TrimRight(newName, string(mailboxDelim))

	mbox, err := u.mailboxLocked(oldName)
	if err != nil {
		return err
	}

	if u.mailboxes[newName] != nil {
		return &imap.Error{
			Type: imap.StatusResponseTypeNo,
			Code: imap.ResponseCodeAlreadyExists,
			Text: "Mailbox already exists",
		}
	}

	mbox.rename(newName)
	u.mailboxes[newName] = mbox
	delete(u.mailboxes, oldName)
	return nil
}

func (u *User) Subscribe(name string) error {
	mbox, err := u.mailbox(name)
	if err != nil {
		return err
	}
	mbox.SetSubscribed(true)
	return nil
}

func (u *User) Unsubscribe(name string) error {
	mbox, err := u.mailbox(name)
	if err != nil {
		return err
	}
	mbox.SetSubscribed(false)
	return nil
}

func (u *User) Namespace() (*imap.NamespaceData, error) {
	return &imap.NamespaceData{
		Personal: []imap.NamespaceDescriptor{{Delim: mailboxDelim}},
	}, nil
}
