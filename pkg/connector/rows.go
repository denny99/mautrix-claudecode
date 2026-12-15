package connector

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Row ist eine Zeile einer Sitzung, wie der Mod sie schickt.
type Row struct {
	SessionID string `json:"session_id"`
	// Project: Name des Projektordners (Ghost-Name "Claude · <project>").
	Project string `json:"project"`
	// Title: Titel der Sitzung (Raumname); leer lässt den alten stehen.
	Title string `json:"title,omitempty"`
	// Role: user (Prompt des Nutzers), assistant (Claudes Text), tool (eine Zeile je Werkzeugaufruf),
	// notice (Hinweis, z. B. "wartet auf Freigabe"), idle (Claude ist fertig: Tippen aus, nichts posten).
	Role string `json:"role"`
	Text string `json:"text"`
	// TS: Zeitpunkt in Unix-Millisekunden; 0 = jetzt.
	TS int64 `json:"ts,omitempty"`
	// ID: Zeilen-ID der Sitzung (uuid des Transkripts) gegen doppeltes Senden; optional.
	ID string `json:"id,omitempty"`
}

const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
	RoleNotice    = "notice"
	RoleIdle      = "idle"
)

// Validate prüft und säubert eine Zeile (Sitzungs-ID klein, Text getrimmt).
func (r *Row) Validate() error {
	sid, err := NormalizeSessionID(r.SessionID)
	if err != nil {
		return err
	}
	r.SessionID = sid
	r.Project = clip(strings.TrimSpace(r.Project), 80)
	r.Title = clip(strings.TrimSpace(r.Title), 120)
	r.ID = clip(strings.TrimSpace(r.ID), 100)
	switch r.Role {
	case RoleUser, RoleAssistant, RoleTool, RoleNotice:
		r.Text = strings.TrimSpace(r.Text)
		if r.Text == "" {
			return fmt.Errorf("leerer Text (role %s)", r.Role)
		}
	case RoleIdle:
	default:
		return fmt.Errorf("unbekannte role %q", r.Role)
	}
	return nil
}

// clip kürzt auf höchstens max Zeichen (Runen), ohne ein Zeichen zu zerschneiden.
func clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// TruncateText kürzt lange Antworten und sagt es dazu.
func TruncateText(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return clip(s, max) + "\n\n… (gekürzt, ganzer Text in Claude Code)"
}
