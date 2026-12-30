// Package gui implements NetMode's embedded desktop interface: a loopback-only
// HTTP + JSON API server, the embedded web assets, and the persistent user
// settings that the desktop window talks to.
package gui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/anormal-kim/NetMode/core"
)

// DefaultProxyPort is the loopback port the local proxy listens on by default.
const DefaultProxyPort = 8080

const (
	minProxyPort = 1
	maxProxyPort = 65535

	configFileName = "config.json"
	configSchema   = 1
)

// Settings is the user's persisted NetMode configuration. It is stored as
// JSON in the OS user config directory (for example
// %AppData%\NetMode\config.json on Windows) - never inside the program folder
// or the repository.
type Settings struct {
	Schema           int    `json:"schema"`
	Mode             string `json:"mode"`
	DoHURL           string `json:"doh_url"`
	SplitSize        int    `json:"split_size"`
	ProxyPort        int    `json:"proxy_port"`
	WelcomeCompleted bool   `json:"welcome_completed"`
}

// DefaultSettings returns the out-of-the-box settings.
func DefaultSettings() Settings {
	return Settings{
		Schema:           configSchema,
		Mode:             string(core.ModeDoH),
		DoHURL:           core.DefaultDoHURL,
		SplitSize:        core.DefaultSplitSize,
		ProxyPort:        DefaultProxyPort,
		WelcomeCompleted: false,
	}
}

// normalize fills zero values with defaults and repairs unknown modes.
func (s Settings) normalize() Settings {
	if s.Schema == 0 {
		s.Schema = configSchema
	}
	if strings.TrimSpace(s.Mode) == "" {
		s.Mode = string(core.ModeDoH)
	}
	s.Mode = strings.ToLower(strings.TrimSpace(s.Mode))
	if !core.Mode(s.Mode).Valid() {
		s.Mode = string(core.ModeDoH)
	}
	if strings.TrimSpace(s.DoHURL) == "" {
		s.DoHURL = core.DefaultDoHURL
	}
	s.DoHURL = strings.TrimSpace(s.DoHURL)
	if s.SplitSize == 0 {
		s.SplitSize = core.DefaultSplitSize
	}
	if s.ProxyPort == 0 {
		s.ProxyPort = DefaultProxyPort
	}
	return s
}

// coreConfig converts settings into the proxy configuration used by core.
func (s Settings) coreConfig() core.Config {
	cfg := core.Config{
		Mode:       core.Mode(s.Mode),
		Listen:     fmt.Sprintf("127.0.0.1:%d", s.ProxyPort),
		DoHURL:     s.DoHURL,
		SplitSize:  s.SplitSize,
		SplitDelay: core.DefaultSplitDelay,
	}
	cfg.Normalize()
	return cfg
}

// validate checks every field and returns a user-facing error message.
func (s Settings) validate() error {
	if s.ProxyPort < minProxyPort || s.ProxyPort > maxProxyPort {
		return fmt.Errorf("proxy port must be between %d and %d", minProxyPort, maxProxyPort)
	}
	if err := s.coreConfig().Validate(); err != nil {
		return err
	}
	if len(s.DoHURL) > 2048 {
		return errors.New("DoH server URL is too long")
	}
	return nil
}

// ConfigPath returns the settings file location inside dir.
func ConfigPath(dir string) string {
	return filepath.Join(dir, configFileName)
}

// DefaultConfigDir returns the per-user NetMode settings directory
// (<os.UserConfigDir>/NetMode). It never points inside the installation folder.
// If the OS config directory cannot be determined it falls back to
// %LOCALAPPDATA%\NetMode, the home directory, and finally the temp directory,
// so a restricted Windows environment can never stop the app from starting.
func DefaultConfigDir() (string, error) {
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, "NetMode"), nil
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "NetMode"), nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".netmode"), nil
	}
	return filepath.Join(os.TempDir(), "NetMode"), nil
}

// LoadSettings reads config.json from dir. A missing file yields the default
// settings and no error. Malformed values are repaired to defaults.
func LoadSettings(dir string) (Settings, error) {
	raw, err := os.ReadFile(ConfigPath(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultSettings(), nil
		}
		return DefaultSettings(), fmt.Errorf("read settings: %w", err)
	}
	s := DefaultSettings()
	if err := json.Unmarshal(raw, &s); err != nil {
		return DefaultSettings(), fmt.Errorf("parse settings: %w", err)
	}
	s = s.normalize()
	if err := s.validate(); err != nil {
		def := DefaultSettings()
		def.WelcomeCompleted = s.WelcomeCompleted
		return def, fmt.Errorf("settings out of range, reset to defaults: %w", err)
	}
	return s, nil
}

// SaveSettings writes config.json atomically into dir with owner-only
// permissions.
func SaveSettings(dir string, s Settings) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create settings directory: %w", err)
	}
	s.Schema = configSchema
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, "config-*.json.tmp")
	if err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write settings: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	_ = os.Chmod(tmpName, 0o600)
	if err := os.Rename(tmpName, ConfigPath(dir)); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	return nil
}
