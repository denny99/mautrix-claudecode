// Claude Code: Matrix-Bridge (mautrix bridgev2), die lokale Claude-Code-Sitzungen als Chats in den
// Messenger bringt. Eine Sitzung ist ein Portal-Raum, Antworten aus Matrix gehen über eine kleine
// HTTP-API zurück an den Claude-Code-Mod auf dem Mac.
package main

import (
	"maunium.net/go/mautrix/bridgev2/matrix/mxmain"

	"claudecode/pkg/connector"
)

// Werden beim Bauen mit -X gesetzt.
var (
	Tag       = "unknown"
	Commit    = "unknown"
	BuildTime = "unknown"
)

var m = mxmain.BridgeMain{
	Name:        "claudecode",
	URL:         "https://github.com/denny99/mautrix-claudecode",
	Description: "Lokale Claude-Code-Sitzungen als Chats im Matrix-Messenger.",
	Version:     "0.1.0",
	Connector:   &connector.ClaudeCodeConnector{},
}

func main() {
	m.InitVersion(Tag, Commit, BuildTime)
	m.Run()
}
