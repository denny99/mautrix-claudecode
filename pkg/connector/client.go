package connector

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
)

// Client ist der NetworkAPI des einen Logins: nimmt Zeilen vom Mod an und reicht Matrix-Nachrichten
// über die Inbox an ihn zurück.
type Client struct {
	Main      *ClaudeCodeConnector
	UserLogin *bridgev2.UserLogin

	msgSeq atomic.Uint64

	mu       sync.Mutex
	sessions map[string]PortalMetadata // was die Bridge zuletzt als Ghost-/Raumname gesetzt hat
}

var _ bridgev2.NetworkAPI = (*Client)(nil)
var _ RowSink = (*Client)(nil)

// ErrOnlyText: Bilder, Dateien usw. kann Claude Code über diesen Weg nicht annehmen.
var ErrOnlyText = bridgev2.WrapErrorInStatus(errors.New("Nur Text geht an Claude Code. Bilder und Dateien bitte direkt in der Sitzung.")).
	WithIsCertain(true).WithErrorAsMessage().WithSendNotice(true)

func newClient(cc *ClaudeCodeConnector, login *bridgev2.UserLogin) *Client {
	return &Client{Main: cc, UserLogin: login, sessions: map[string]PortalMetadata{}}
}

func (c *Client) Connect(ctx context.Context) {
	c.UserLogin.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnected})
}

func (c *Client) Disconnect() {}

func (c *Client) IsLoggedIn() bool { return true }

func (c *Client) LogoutRemote(ctx context.Context) {}

func (c *Client) IsThisUser(ctx context.Context, userID networkid.UserID) bool {
	return userID == selfUserID(c.UserLogin.ID)
}

func (c *Client) portalKey(session string) networkid.PortalKey {
	return networkid.PortalKey{ID: sessionPortalID(session), Receiver: c.UserLogin.ID}
}

// meta: was zu einer Sitzung bekannt ist (Cache, sonst Portal-Metadaten aus der DB).
func (c *Client) meta(ctx context.Context, session string) (PortalMetadata, bool) {
	c.mu.Lock()
	m, ok := c.sessions[session]
	c.mu.Unlock()
	if ok {
		return m, true
	}
	portal, err := c.Main.Bridge.GetExistingPortalByKey(ctx, c.portalKey(session))
	if err != nil || portal == nil {
		return PortalMetadata{}, false
	}
	if pm, ok := portal.Metadata.(*PortalMetadata); ok && pm != nil {
		c.mu.Lock()
		c.sessions[session] = *pm
		c.mu.Unlock()
		return *pm, true
	}
	return PortalMetadata{}, false
}

func (c *Client) ghostInfo(session string, m PortalMetadata) *bridgev2.UserInfo {
	return &bridgev2.UserInfo{
		Name:        ptr.Ptr(GhostName(m.Project)),
		IsBot:       ptr.Ptr(true),
		Identifiers: []string{"claudecode:" + session},
		Avatar:      c.Main.logoAvatar(),
	}
}

func (c *Client) chatInfo(session string, m PortalMetadata) *bridgev2.ChatInfo {
	ghost := sessionGhostID(session)
	topic := "Claude-Code-Sitzung " + session
	if m.Project != "" {
		topic = "Claude Code in " + m.Project + " · Sitzung " + session
	}
	return &bridgev2.ChatInfo{
		Name:   ptr.Ptr(RoomName(m.Title, m.Project)),
		Topic:  ptr.Ptr(topic),
		Avatar: c.Main.logoAvatar(),
		Type:   ptr.Ptr(database.RoomTypeDM),
		Members: &bridgev2.ChatMemberList{
			IsFull:      true,
			OtherUserID: ghost,
			Members: []bridgev2.ChatMember{
				{EventSender: bridgev2.EventSender{IsFromMe: true, Sender: selfUserID(c.UserLogin.ID)}, Membership: event.MembershipJoin},
				{EventSender: bridgev2.EventSender{Sender: ghost}, Membership: event.MembershipJoin, UserInfo: c.ghostInfo(session, m)},
			},
		},
		ExtraUpdates: func(ctx context.Context, portal *bridgev2.Portal) bool {
			pm, ok := portal.Metadata.(*PortalMetadata)
			if !ok || pm == nil {
				portal.Metadata = &PortalMetadata{Project: m.Project, Title: m.Title}
				return true
			}
			if *pm == m {
				return false
			}
			*pm = m
			return true
		},
	}
}

func (c *Client) GetChatInfo(ctx context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	session, ok := sessionFromPortal(portal.ID)
	if !ok {
		return nil, fmt.Errorf("unbekannter Chat %q", portal.ID)
	}
	m, _ := c.meta(ctx, session)
	return c.chatInfo(session, m), nil
}

func (c *Client) GetUserInfo(ctx context.Context, ghost *bridgev2.Ghost) (*bridgev2.UserInfo, error) {
	if strings.HasPrefix(string(ghost.ID), "nutzer_") {
		return &bridgev2.UserInfo{Name: ptr.Ptr(strings.TrimPrefix(string(ghost.ID), "nutzer_"))}, nil
	}
	session := string(ghost.ID)
	m, _ := c.meta(ctx, session)
	return c.ghostInfo(session, m), nil
}

// GetCapabilities: nur Text in Richtung Claude Code.
func (c *Client) GetCapabilities(ctx context.Context, portal *bridgev2.Portal) *event.RoomFeatures {
	return &event.RoomFeatures{
		ID: "io.github.denny99.claudecode.capabilities.2026_12_15",
		Formatting: event.FormattingFeatureMap{
			event.FmtBold:       event.CapLevelDropped,
			event.FmtItalic:     event.CapLevelDropped,
			event.FmtInlineCode: event.CapLevelDropped,
			event.FmtCodeBlock:  event.CapLevelDropped,
		},
		File:            event.FileFeatureMap{},
		MaxTextLength:   20000,
		Reply:           event.CapLevelDropped,
		Edit:            event.CapLevelRejected,
		Delete:          event.CapLevelRejected,
		Reaction:        event.CapLevelRejected,
		Thread:          event.CapLevelUnsupported,
		LocationMessage: event.CapLevelRejected,
		Poll:            event.CapLevelRejected,
	}
}

// HandleMatrixMessage legt die Nachricht in die Inbox, von wo der Mod sie in die Sitzung gibt.
func (c *Client) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	switch msg.Content.MsgType {
	case event.MsgText, event.MsgNotice, event.MsgEmote:
	default:
		return nil, ErrOnlyText
	}
	session, ok := sessionFromPortal(msg.Portal.ID)
	if !ok {
		return nil, fmt.Errorf("unbekannter Chat %q", msg.Portal.ID)
	}
	if _, err := c.Main.Bridge.GetGhostByID(ctx, selfUserID(c.UserLogin.ID)); err != nil {
		return nil, fmt.Errorf("Absender anlegen: %w", err)
	}
	text := strings.TrimSpace(msg.Content.Body)
	ts := time.UnixMilli(msg.Event.Timestamp)
	if text != "" {
		c.Main.Inbox.Push(session, text, string(msg.Event.ID), ts)
	}
	return &bridgev2.MatrixMessageResponse{
		DB: &database.Message{
			ID:        networkid.MessageID(msg.Event.ID),
			SenderID:  selfUserID(c.UserLogin.ID),
			Timestamp: ts,
		},
	}, nil
}

// Delivered: der Ghost der Sitzung liest die abgeholten Nachrichten (Lesebestätigung in Matrix).
func (c *Client) Delivered(msgs []InboxMessage) {
	last := map[string]InboxMessage{}
	for _, m := range msgs {
		last[m.SessionID] = m
	}
	for session, m := range last {
		c.UserLogin.QueueRemoteEvent(&simplevent.Receipt{
			EventMeta: simplevent.EventMeta{
				Type:      bridgev2.RemoteEventReadReceipt,
				PortalKey: c.portalKey(session),
				Sender:    bridgev2.EventSender{Sender: sessionGhostID(session)},
				Timestamp: time.Now(),
			},
			LastTarget: networkid.MessageID(m.EventID),
		})
	}
}

// HandleRows bringt Zeilen des Mods nach Matrix, in der Reihenfolge, in der sie kommen.
func (c *Client) HandleRows(ctx context.Context, rows []Row) error {
	for _, r := range rows {
		if r.Role == RoleIdle {
			// Nur Tippen aus: legt für eine unbekannte Sitzung keinen Raum an.
			if _, known := c.meta(ctx, r.SessionID); known {
				c.typing(r.SessionID, 0)
			}
			continue
		}
		c.syncSession(ctx, r)
		ts := time.Now()
		if r.TS > 0 {
			ts = time.UnixMilli(r.TS)
		}
		switch r.Role {
		case RoleUser:
			c.send(r, ts, bridgev2.EventSender{IsFromMe: true, SenderLogin: c.UserLogin.ID, Sender: selfUserID(c.UserLogin.ID)}, event.MsgText, false)
			c.typing(r.SessionID, 2*time.Minute)
		case RoleAssistant:
			c.send(r, ts, c.ghostSender(r.SessionID), event.MsgText, true)
			c.typing(r.SessionID, 2*time.Minute)
		case RoleTool:
			c.send(r, ts, c.ghostSender(r.SessionID), event.MsgNotice, false)
			c.typing(r.SessionID, 2*time.Minute)
		case RoleNotice:
			c.typing(r.SessionID, 0)
			c.send(r, ts, c.ghostSender(r.SessionID), event.MsgNotice, false)
		}
	}
	return nil
}

func (c *Client) ghostSender(session string) bridgev2.EventSender {
	return bridgev2.EventSender{Sender: sessionGhostID(session)}
}

// syncSession legt den Raum an oder frischt Ghost- und Raumname auf, wenn Projekt oder Titel neu sind.
func (c *Client) syncSession(ctx context.Context, r Row) {
	old, known := c.meta(ctx, r.SessionID)
	next := old
	if r.Project != "" {
		next.Project = r.Project
	}
	if r.Title != "" {
		next.Title = r.Title
	}
	if known && next == old {
		return
	}
	c.mu.Lock()
	c.sessions[r.SessionID] = next
	c.mu.Unlock()
	c.UserLogin.QueueRemoteEvent(&simplevent.ChatResync{
		EventMeta: simplevent.EventMeta{
			Type:         bridgev2.RemoteEventChatResync,
			PortalKey:    c.portalKey(r.SessionID),
			CreatePortal: true,
			Timestamp:    time.Now(),
		},
		ChatInfo: c.chatInfo(r.SessionID, next),
	})
	if known && next.Project != old.Project {
		// Der Ghost-Name hängt am Projekt: neu setzen.
		if ghost, err := c.Main.Bridge.GetGhostByID(ctx, sessionGhostID(r.SessionID)); err == nil {
			ghost.UpdateInfo(ctx, c.ghostInfo(r.SessionID, next))
		}
	}
}

func (c *Client) send(r Row, ts time.Time, sender bridgev2.EventSender, msgType event.MessageType, markdown bool) {
	msgID := r.ID
	if msgID == "" {
		msgID = fmt.Sprintf("cc-%s-%d-%d", r.SessionID, time.Now().UnixNano(), c.msgSeq.Add(1))
	}
	text := TruncateText(r.Text, c.Main.Config.MaxTextLength)
	c.UserLogin.QueueRemoteEvent(&simplevent.Message[string]{
		EventMeta: simplevent.EventMeta{
			Type:         bridgev2.RemoteEventMessage,
			PortalKey:    c.portalKey(r.SessionID),
			Sender:       sender,
			CreatePortal: true,
			Timestamp:    ts,
		},
		ID:   networkid.MessageID(msgID),
		Data: text,
		ConvertMessageFunc: func(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, text string) (*bridgev2.ConvertedMessage, error) {
			return convertText(text, msgType, markdown), nil
		},
	})
}

// convertText: Claudes Antworten sind Markdown und werden zu HTML; Prompts und Werkzeugzeilen bleiben Text.
func convertText(text string, msgType event.MessageType, markdown bool) *bridgev2.ConvertedMessage {
	var content event.MessageEventContent
	if markdown {
		content = format.RenderMarkdown(text, true, false)
	} else {
		content = event.MessageEventContent{Body: text}
	}
	content.MsgType = msgType
	return &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{Type: event.EventMessage, Content: &content}}}
}

func (c *Client) typing(session string, timeout time.Duration) {
	c.UserLogin.QueueRemoteEvent(&simplevent.Typing{
		EventMeta: simplevent.EventMeta{
			Type:      bridgev2.RemoteEventTyping,
			PortalKey: c.portalKey(session),
			Sender:    c.ghostSender(session),
			Timestamp: time.Now(),
		},
		Timeout: timeout,
		Type:    bridgev2.TypingTypeText,
	})
}
