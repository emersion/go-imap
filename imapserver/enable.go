package imapserver

import (
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/internal"
	"github.com/emersion/go-imap/v2/internal/imapwire"
)

func (c *Conn) handleEnable(dec *imapwire.Decoder) error {
	var requested []imap.Cap
	for dec.SP() {
		cap, err := internal.ExpectCap(dec)
		if err != nil {
			return err
		}
		requested = append(requested, cap)
	}
	if !dec.ExpectCRLF() {
		return dec.Err()
	}

	if err := c.checkState(imap.ConnStateAuthenticated); err != nil {
		return err
	}

	condStoreEnabling := false
	var enabled []imap.Cap
	for _, req := range requested {
		switch req {
		case imap.CapCondStore:
			condStoreEnabling = true
			fallthrough
		case imap.CapIMAP4rev2, imap.CapUTF8Accept:
			enabled = append(enabled, req)
		}
	}

	c.enable(enabled...)

	if condStoreEnabling {
		if err := c.sendHighestModSeqIfSelected(); err != nil {
			return err
		}
	}

	enc := newResponseEncoder(c)
	defer enc.end()
	enc.Atom("*").SP().Atom("ENABLED")
	for _, c := range enabled {
		enc.SP().Atom(string(c))
	}
	return enc.CRLF()
}

func (c *Conn) enable(caps ...imap.Cap) bool {
	hasNew := false
	c.mutex.Lock()
	for _, e := range caps {
		if _, ok := c.enabled[e]; !ok {
			hasNew = true
		}
		c.enabled[e] = struct{}{}
	}
	c.mutex.Unlock()
	return hasNew
}
