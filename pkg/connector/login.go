package connector

import (
	"context"
	"fmt"

	"maunium.net/go/mautrix/bridgev2"
)

// Login: es gibt nichts abzufragen. "login" beim Bot legt den Anker für die Sitzungen an; die API legt
// ihn für network.matrix_user auch selbst an, sobald der Mod die erste Zeile schickt.

func (cc *ClaudeCodeConnector) GetLoginFlows() []bridgev2.LoginFlow {
	return []bridgev2.LoginFlow{{
		Name:        "Claude Code auf dem Mac",
		Description: "Sitzungen kommen vom Claude-Code-Mod; hier ist nichts einzugeben.",
		ID:          loginFlowID,
	}}
}

func (cc *ClaudeCodeConnector) CreateLogin(ctx context.Context, user *bridgev2.User, flowID string) (bridgev2.LoginProcess, error) {
	if flowID != loginFlowID {
		return nil, fmt.Errorf("unbekannter Login-Weg %q", flowID)
	}
	return &macLogin{user: user, main: cc}, nil
}

type macLogin struct {
	user *bridgev2.User
	main *ClaudeCodeConnector
}

var _ bridgev2.LoginProcess = (*macLogin)(nil)

func (ml *macLogin) Start(ctx context.Context) (*bridgev2.LoginStep, error) {
	if ml.main.Config.MatrixUser != "" && string(ml.user.MXID) != ml.main.Config.MatrixUser {
		return nil, fmt.Errorf("die API dieser Bridge gehört %s", ml.main.Config.MatrixUser)
	}
	ul, err := ml.main.newLogin(ctx, ml.user)
	if err != nil {
		return nil, err
	}
	return &bridgev2.LoginStep{
		Type:   bridgev2.LoginStepTypeComplete,
		StepID: "io.github.denny99.claudecode.complete",
		Instructions: "Fertig. Jede Claude-Code-Sitzung mit dem Mod claudecode-bridge erscheint jetzt als eigener Chat. " +
			"Eine Antwort dort geht als dein Prompt in die Sitzung.",
		CompleteParams: &bridgev2.LoginCompleteParams{UserLoginID: ul.ID, UserLogin: ul},
	}, nil
}

func (ml *macLogin) Cancel() {}
