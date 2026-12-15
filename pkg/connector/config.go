package connector

import (
	_ "embed"
	"fmt"
	"os"
	"strings"

	up "go.mau.fi/util/configupgrade"
)

//go:embed example-config.yaml
var ExampleConfig string

// Config ist der Block network: in der config.yaml der Bridge.
type Config struct {
	// MatrixUser: wessen Sitzungen die API bringt (z. B. @alice:example.com).
	MatrixUser    string    `yaml:"matrix_user"`
	API           APIConfig `yaml:"api"`
	MaxTextLength int       `yaml:"max_text_length"`
}

// APIConfig: HTTP-API für den Mod.
type APIConfig struct {
	Listen        string `yaml:"listen"`
	TokenFile     string `yaml:"token_file"`
	InboxTTLHours int    `yaml:"inbox_ttl_hours"`
}

func upgradeConfig(helper up.Helper) {
	helper.Copy(up.Str, "matrix_user")
	helper.Copy(up.Str, "api", "listen")
	helper.Copy(up.Str, "api", "token_file")
	helper.Copy(up.Int, "api", "inbox_ttl_hours")
	helper.Copy(up.Int, "max_text_length")
}

func (cc *ClaudeCodeConnector) GetConfig() (string, any, up.Upgrader) {
	return ExampleConfig, &cc.Config, &up.StructUpgrader{
		SimpleUpgrader: up.SimpleUpgrader(upgradeConfig),
		Base:           ExampleConfig,
	}
}

func (c *Config) applyDefaults() {
	if c.API.Listen == "" {
		c.API.Listen = "0.0.0.0:29343"
	}
	if c.API.InboxTTLHours <= 0 {
		c.API.InboxTTLHours = 24
	}
	if c.MaxTextLength <= 0 {
		c.MaxTextLength = 30000
	}
}

// readToken liest das API-Token aus der Datei. Zu kurze Tokens werden abgelehnt.
func readToken(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("network.api.token_file ist leer")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("API-Token lesen: %w", err)
	}
	tok := strings.TrimSpace(string(b))
	if len(tok) < 32 {
		return "", fmt.Errorf("API-Token in %s ist zu kurz (mindestens 32 Zeichen)", path)
	}
	return tok, nil
}
