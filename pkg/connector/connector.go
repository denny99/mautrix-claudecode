package connector

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/matrix"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/id"
)

// ClaudeCodeConnector ist der NetworkConnector: Claude-Code-Sitzungen (über die API vom Mod) ↔ Matrix.
type ClaudeCodeConnector struct {
	Bridge *bridgev2.Bridge
	Config Config
	Inbox  *Inbox

	server *http.Server

	logoMu  sync.Mutex
	logoMXC id.ContentURIString
}

var _ bridgev2.NetworkConnector = (*ClaudeCodeConnector)(nil)

// UserLoginMetadata: nichts Geheimes, der Login ist nur der Anker für die Sitzungen.
type UserLoginMetadata struct{}

// PortalMetadata: Projekt und Titel der Sitzung, damit Ghost- und Raumname einen Neustart überstehen.
type PortalMetadata struct {
	Project string `json:"project,omitempty"`
	Title   string `json:"title,omitempty"`
}

//go:embed icons/claude.png
var logoPNG []byte

const logoAvatarID = networkid.AvatarID("claude-logo-v1")

const loginFlowID = "mac"

func (cc *ClaudeCodeConnector) GetName() bridgev2.BridgeName {
	return bridgev2.BridgeName{
		DisplayName:          "Claude Code",
		NetworkURL:           "https://claude.com/claude-code",
		NetworkID:            "claudecode",
		BeeperBridgeType:     "claudecode",
		DefaultPort:          29342,
		DefaultCommandPrefix: "!claude",
	}
}

func (cc *ClaudeCodeConnector) Init(bridge *bridgev2.Bridge) {
	cc.Bridge = bridge
	cc.Config.applyDefaults()
	cc.Inbox = NewInbox(time.Duration(cc.Config.API.InboxTTLHours) * time.Hour)
}

// Start startet die API für den Mod. Ohne Token-Datei läuft die Bridge weiter, nur ohne API
// (Fehler im Log), damit ein fehlendes Token nicht alles lahmlegt.
func (cc *ClaudeCodeConnector) Start(ctx context.Context) error {
	log := cc.Bridge.Log.With().Str("component", "mod_api").Logger()
	if cc.Config.MatrixUser == "" {
		log.Warn().Msg("network.matrix_user ist leer: die API nimmt nichts an")
	}
	go cc.ensureBotAvatar(cc.Bridge.BackgroundCtx)
	token, err := readToken(cc.Config.API.TokenFile)
	if err != nil {
		log.Error().Err(err).Msg("API für den Mod bleibt aus")
		return nil
	}
	api := NewAPI(token, cc.Inbox, cc.sinkForAPI)
	cc.server = &http.Server{
		Addr:              cc.Config.API.Listen,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      api.MaxWait + 15*time.Second,
		BaseContext:       func(net.Listener) context.Context { return cc.Bridge.BackgroundCtx },
	}
	go func() {
		log.Info().Str("listen", cc.Config.API.Listen).Msg("API für den Mod startet")
		if err := cc.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error().Err(err).Msg("API für den Mod beendet")
		}
	}()
	return nil
}

// sinkForAPI: der Client des Logins von network.matrix_user; legt den Login beim ersten Mal an.
func (cc *ClaudeCodeConnector) sinkForAPI(ctx context.Context) (RowSink, error) {
	if cc.Config.MatrixUser == "" {
		return nil, ErrNoLogin
	}
	user, err := cc.Bridge.GetUserByMXID(ctx, id.UserID(cc.Config.MatrixUser))
	if err != nil {
		return nil, fmt.Errorf("Nutzer laden: %w", err)
	}
	login := user.GetDefaultLogin()
	if login == nil {
		login, err = cc.newLogin(ctx, user)
		if err != nil {
			return nil, err
		}
	}
	client, ok := login.Client.(*Client)
	if !ok || client == nil {
		return nil, ErrNoLogin
	}
	return client, nil
}

func (cc *ClaudeCodeConnector) newLogin(ctx context.Context, user *bridgev2.User) (*bridgev2.UserLogin, error) {
	ul, err := user.NewLogin(ctx, &database.UserLogin{
		ID:         networkid.UserLoginID(user.MXID.Localpart()),
		RemoteName: "Claude Code",
		Metadata:   &UserLoginMetadata{},
	}, &bridgev2.NewLoginParams{DeleteOnConflict: true})
	if err != nil {
		return nil, fmt.Errorf("Login anlegen: %w", err)
	}
	ul.Client.Connect(ul.Log.WithContext(cc.Bridge.BackgroundCtx))
	return ul, nil
}

func (cc *ClaudeCodeConnector) Stop() {
	if cc.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = cc.server.Shutdown(ctx)
	}
}

func (cc *ClaudeCodeConnector) GetCapabilities() *bridgev2.NetworkGeneralCapabilities {
	return &bridgev2.NetworkGeneralCapabilities{}
}

func (cc *ClaudeCodeConnector) GetBridgeInfoVersion() (info, capabilities int) {
	return 1, 1
}

func (cc *ClaudeCodeConnector) GetDBMetaTypes() database.MetaTypes {
	return database.MetaTypes{
		UserLogin: func() any { return &UserLoginMetadata{} },
		Portal:    func() any { return &PortalMetadata{} },
	}
}

func (cc *ClaudeCodeConnector) LoadUserLogin(ctx context.Context, login *bridgev2.UserLogin) error {
	if _, ok := login.Metadata.(*UserLoginMetadata); !ok {
		login.Metadata = &UserLoginMetadata{}
	}
	login.Client = newClient(cc, login)
	return nil
}

// logoAvatar: das Claude-Logo für Ghosts und Räume. Nach dem ersten Hochladen als fertige mxc (mit
// Hash, sonst hält bridgev2 den Avatar für unverändert), vorher zum Hochladen.
func (cc *ClaudeCodeConnector) logoAvatar() *bridgev2.Avatar {
	cc.logoMu.Lock()
	mxc := cc.logoMXC
	cc.logoMu.Unlock()
	hash := sha256.Sum256(logoPNG)
	if mxc != "" {
		return &bridgev2.Avatar{ID: logoAvatarID, MXC: mxc, Hash: hash}
	}
	return &bridgev2.Avatar{
		ID:   logoAvatarID,
		Hash: hash,
		Get:  func(context.Context) ([]byte, error) { return logoPNG, nil },
	}
}

// ensureBotAvatar lädt das Logo einmal je Start als Bot hoch, setzt es als Bild des Bots, wenn der noch
// keins hat, und merkt sich die mxc für Ghosts und Räume.
func (cc *ClaudeCodeConnector) ensureBotAvatar(ctx context.Context) {
	mc, ok := cc.Bridge.Matrix.(*matrix.Connector)
	if !ok || mc.Bot == nil {
		return
	}
	log := cc.Bridge.Log.With().Str("component", "logo").Logger()
	resp, err := mc.Bot.UploadBytesWithName(ctx, logoPNG, "image/png", "claude.png")
	if err != nil {
		log.Warn().Err(err).Msg("Logo nicht hochgeladen")
		return
	}
	cc.logoMu.Lock()
	cc.logoMXC = resp.ContentURI.CUString()
	cc.logoMu.Unlock()
	cur, err := mc.Bot.GetAvatarURL(ctx, mc.Bot.UserID)
	if err == nil && cur.IsEmpty() {
		if err = mc.Bot.SetAvatarURL(ctx, resp.ContentURI); err != nil {
			log.Warn().Err(err).Msg("Bot-Bild nicht gesetzt")
		}
	}
}
