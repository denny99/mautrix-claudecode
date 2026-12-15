package connector

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// InboxMessage: eine Matrix-Nachricht an eine Sitzung, die der Mod abholt.
type InboxMessage struct {
	Seq       uint64 `json:"seq"`
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	TS        int64  `json:"ts"`
	EventID   string `json:"event_id"`
}

// Inbox hält Matrix-Nachrichten, bis der Mod sie per Long-Poll abholt. Der Mod merkt sich den Cursor
// (letzte gesehene Seq) und Boot (zufällig je Start der Bridge); nach einem Neustart der Bridge fängt
// er bei 0 an. Nachrichten verfallen nach TTL; mehr als Max werden vorn abgeschnitten.
type Inbox struct {
	TTL time.Duration
	Max int
	Now func() time.Time

	mu     sync.Mutex
	boot   string
	seq    uint64
	items  []InboxMessage
	notify chan struct{}
}

func NewInbox(ttl time.Duration) *Inbox {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return &Inbox{TTL: ttl, Max: 500, Now: time.Now, boot: hex.EncodeToString(b), notify: make(chan struct{})}
}

func (in *Inbox) Boot() string { return in.boot }

// Push legt eine Nachricht ab und weckt wartende Polls.
func (in *Inbox) Push(session, text, eventID string, ts time.Time) InboxMessage {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.seq++
	msg := InboxMessage{Seq: in.seq, SessionID: session, Text: text, TS: ts.UnixMilli(), EventID: eventID}
	in.items = append(in.items, msg)
	in.trimLocked()
	close(in.notify)
	in.notify = make(chan struct{})
	return msg
}

func (in *Inbox) trimLocked() {
	cut := 0
	if in.TTL > 0 {
		limit := in.Now().Add(-in.TTL).UnixMilli()
		for cut < len(in.items) && in.items[cut].TS < limit {
			cut++
		}
	}
	if extra := len(in.items) - cut - in.Max; in.Max > 0 && extra > 0 {
		cut += extra
	}
	if cut > 0 {
		in.items = append([]InboxMessage(nil), in.items[cut:]...)
	}
}

// collectLocked: Nachrichten nach after für die Sitzungen (leer = alle).
func (in *Inbox) collectLocked(sessions map[string]bool, after uint64) []InboxMessage {
	in.trimLocked()
	var out []InboxMessage
	for _, it := range in.items {
		if it.Seq > after && (len(sessions) == 0 || sessions[it.SessionID]) {
			out = append(out, it)
		}
	}
	return out
}

// Poll wartet höchstens wait auf Nachrichten nach after. Passt boot nicht (Bridge neu gestartet),
// zählt after als 0. Gibt die Nachrichten und den neuen Cursor zurück.
func (in *Inbox) Poll(ctx context.Context, sessions map[string]bool, boot string, after uint64, wait time.Duration) ([]InboxMessage, uint64) {
	if boot != in.boot {
		after = 0
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		in.mu.Lock()
		out := in.collectLocked(sessions, after)
		cursor := in.seq
		ch := in.notify
		in.mu.Unlock()
		if len(out) > 0 || wait <= 0 {
			if cursor < after {
				cursor = after
			}
			return out, cursor
		}
		select {
		case <-ch:
		case <-deadline.C:
			return nil, max(cursor, after)
		case <-ctx.Done():
			return nil, max(cursor, after)
		}
	}
}
