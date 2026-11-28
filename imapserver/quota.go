package imapserver

import (
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/internal/imapwire"
)

// SessionQuota is an IMAP session which supports the QUOTA extension
// (RFC 9208).
//
// Unless the session also implements SessionQuotaSet, SETQUOTA is rejected
// with NOPERM and QUOTASET is not advertised.
type SessionQuota interface {
	Session

	// QuotaResourceTypes returns the resource types supported by the server.
	// Each is advertised as a QUOTA=RES-<type> capability. QUOTA responses
	// only list these resource types, in this order.
	QuotaResourceTypes() []imap.QuotaResourceType

	// GetQuota returns the usage and limits for a quota root. An unknown
	// root should be reported with an error.
	//
	// A resource without a limit must be left out of QuotaData.Resources. A
	// quota root must have at least one resource with a limit.
	GetQuota(root string) (*imap.QuotaData, error)

	// GetQuotaRoot returns the quota roots for a mailbox, along with their
	// usage and limits. The list may be empty if no quota root applies.
	GetQuotaRoot(mailbox string) ([]imap.QuotaData, error)
}

// SessionQuotaSet is an IMAP session which supports the SETQUOTA command
// of the QUOTA extension (RFC 9208). QUOTASET is advertised.
type SessionQuotaSet interface {
	SessionQuota

	// SetQuota replaces the resource limits of a quota root. Any resource not
	// in limits has no limit afterwards. limits is empty when the client
	// removes every limit. Only resource types returned by
	// QuotaResourceTypes are passed, at most once each.
	//
	// Whether the user may change the limits of root, and whether an unknown
	// root is created, is up to the session. A refusal should be reported
	// with an error, NOPERM for a permission problem.
	//
	// The returned quota root, when not nil and with at least one limited
	// resource, is sent as an untagged QUOTA response.
	SetQuota(root string, limits map[imap.QuotaResourceType]int64) (*imap.QuotaData, error)
}

func (c *Conn) handleGetQuota(dec *imapwire.Decoder) error {
	var root string
	if !dec.ExpectSP() || !dec.ExpectAString(&root) || !dec.ExpectCRLF() {
		return dec.Err()
	}

	if err := c.checkState(imap.ConnStateAuthenticated); err != nil {
		return err
	}

	session, ok := c.session.(SessionQuota)
	if !ok {
		return newClientBugError("QUOTA is not supported")
	}

	data, err := session.GetQuota(root)
	if err != nil {
		return err
	}

	resources, err := quotaResources(session.QuotaResourceTypes(), data)
	if err != nil {
		return err
	}

	return c.writeQuota(data, resources)
}

func (c *Conn) handleGetQuotaRoot(dec *imapwire.Decoder) error {
	var mailbox string
	if !dec.ExpectSP() || !dec.ExpectMailbox(&mailbox) || !dec.ExpectCRLF() {
		return dec.Err()
	}

	if err := c.checkState(imap.ConnStateAuthenticated); err != nil {
		return err
	}

	session, ok := c.session.(SessionQuota)
	if !ok {
		return newClientBugError("QUOTA is not supported")
	}

	l, err := session.GetQuotaRoot(mailbox)
	if err != nil {
		return err
	}

	types := session.QuotaResourceTypes()
	resources := make([][]imap.QuotaResourceType, len(l))
	for i := range l {
		resources[i], err = quotaResources(types, &l[i])
		if err != nil {
			return err
		}
	}

	if err := c.writeQuotaRoot(mailbox, l); err != nil {
		return err
	}
	for i := range l {
		if err := c.writeQuota(&l[i], resources[i]); err != nil {
			return err
		}
	}
	return nil
}

func (c *Conn) handleSetQuota(dec *imapwire.Decoder) error {
	var root string
	if !dec.ExpectSP() || !dec.ExpectAString(&root) || !dec.ExpectSP() {
		return dec.Err()
	}
	// The whole command is parsed before it is checked, so that the
	// connection stays in sync after a refusal
	limits := make(map[imap.QuotaResourceType]int64)
	var duplicate imap.QuotaResourceType
	err := dec.ExpectList(func() error {
		var (
			name  string
			limit int64
		)
		if !dec.ExpectAtom(&name) || !dec.ExpectSP() || !dec.ExpectNumber64(&limit) {
			return dec.Err()
		}
		typ := imap.QuotaResourceType(strings.ToUpper(name))
		if _, ok := limits[typ]; ok && duplicate == "" {
			duplicate = typ
		}
		limits[typ] = limit
		return nil
	})
	if err != nil {
		return err
	}
	if !dec.ExpectCRLF() {
		return dec.Err()
	}

	if err := c.checkState(imap.ConnStateAuthenticated); err != nil {
		return err
	}

	quotaSession, ok := c.session.(SessionQuota)
	if !ok {
		return newClientBugError("QUOTA is not supported")
	}
	session, ok := quotaSession.(SessionQuotaSet)
	if !ok {
		return &imap.Error{
			Type: imap.StatusResponseTypeNo,
			Code: imap.ResponseCodeNoPerm,
			Text: "Quota limits cannot be changed",
		}
	}

	if duplicate != "" {
		return &imap.Error{
			Type: imap.StatusResponseTypeBad,
			Text: fmt.Sprintf("Quota resource %v listed more than once", duplicate),
		}
	}
	supported := make(map[imap.QuotaResourceType]bool)
	for _, typ := range session.QuotaResourceTypes() {
		supported[typ] = true
	}
	for typ := range limits {
		if !supported[typ] {
			return &imap.Error{
				Type: imap.StatusResponseTypeNo,
				Text: fmt.Sprintf("Quota resource %v is not supported", typ),
			}
		}
	}

	data, err := session.SetQuota(root, limits)
	if err != nil {
		return err
	}
	if data == nil || len(data.Resources) == 0 {
		// quota-list needs at least one resource
		return nil
	}
	resources, err := quotaResources(session.QuotaResourceTypes(), data)
	if err != nil {
		return err
	}
	return c.writeQuota(data, resources)
}

func (c *Conn) writeQuotaRoot(mailbox string, l []imap.QuotaData) error {
	enc := newResponseEncoder(c)
	defer enc.end()
	enc.Atom("*").SP().Atom("QUOTAROOT").SP().Mailbox(mailbox)
	for _, data := range l {
		enc.SP().String(data.Root)
	}
	return enc.CRLF()
}

// quotaResources returns the resource types of data to write, in the order
// given by the session.
func quotaResources(types []imap.QuotaResourceType, data *imap.QuotaData) ([]imap.QuotaResourceType, error) {
	var l []imap.QuotaResourceType
	for _, typ := range types {
		res, ok := data.Resources[typ]
		if !ok {
			continue
		}
		if res.Usage < 0 || res.Limit < 0 {
			return nil, fmt.Errorf("imapserver: negative usage or limit for quota resource %v in root %q", typ, data.Root)
		}
		l = append(l, typ)
	}
	if len(l) == 0 {
		// RFC 9208 requires at least one resource in a QUOTA response
		return nil, fmt.Errorf("imapserver: no resource with a limit in quota root %q", data.Root)
	}
	return l, nil
}

func (c *Conn) writeQuota(data *imap.QuotaData, resources []imap.QuotaResourceType) error {
	enc := newResponseEncoder(c)
	defer enc.end()
	enc.Atom("*").SP().Atom("QUOTA").SP().String(data.Root).SP()
	enc.List(len(resources), func(i int) {
		res := data.Resources[resources[i]]
		enc.Atom(string(resources[i])).SP().Number64(res.Usage).SP().Number64(res.Limit)
	})
	return enc.CRLF()
}
