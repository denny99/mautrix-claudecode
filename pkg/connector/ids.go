package connector

import (
	"fmt"
	"regexp"
	"strings"

	"maunium.net/go/mautrix/bridgev2/networkid"
)

// IDs: eine Claude-Code-Sitzung ist ein Portal "s:<session>" mit einem eigenen Ghost, dessen ID die
// Sitzungs-ID ist (@claudecode_<session>). Sitzungs-IDs von Claude Code sind UUIDs; erlaubt ist, was
// auch ein Matrix-Localpart erlaubt, kleingeschrieben.

const portalPrefix = "s:"

var sessionIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._=-]{0,99}$`)

// NormalizeSessionID prüft eine Sitzungs-ID aus der API und schreibt sie klein.
func NormalizeSessionID(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if !sessionIDPattern.MatchString(s) {
		return "", fmt.Errorf("ungültige session_id %q", raw)
	}
	return s, nil
}

func sessionPortalID(session string) networkid.PortalID {
	return networkid.PortalID(portalPrefix + session)
}

// sessionFromPortal: Sitzungs-ID zum Portal, ok=false bei fremden Portalen.
func sessionFromPortal(id networkid.PortalID) (string, bool) {
	s := string(id)
	if !strings.HasPrefix(s, portalPrefix) || len(s) == len(portalPrefix) {
		return "", false
	}
	return strings.TrimPrefix(s, portalPrefix), true
}

func sessionGhostID(session string) networkid.UserID {
	return networkid.UserID(session)
}

// GhostName: "Claude · messenger" (Projektordner), ohne Projekt nur "Claude".
func GhostName(project string) string {
	project = strings.TrimSpace(project)
	if project == "" {
		return "Claude"
	}
	return "Claude · " + project
}

// RoomName: Titel der Sitzung, sonst wie der Ghost.
func RoomName(title, project string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return GhostName(project)
	}
	return title
}

// selfUserID steht als Absender an den eigenen Nachrichten des Nutzers in der DB (message.sender_id braucht eine
// Ghost-Zeile). Sichtbar wird sie nie: mit Double Puppet schreibt der echte Matrix-Nutzer.
func selfUserID(login networkid.UserLoginID) networkid.UserID {
	return networkid.UserID("nutzer_" + string(login))
}
