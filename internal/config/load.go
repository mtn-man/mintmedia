// Package config loads, normalizes, and validates Mintmedia configuration.
//
// Design goals (v1):
// - TOML is the on-disk format (user-edited).
// - Go code defines the schema, applies defaults, expands paths/env vars, and validates.
// - TOML uses snake_case keys/tables; Go uses CamelCase fields.
// - Backwards compatibility with the legacy bash config is intentionally NOT a goal.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/mtn-man/mintmedia/internal/notify"
)

// defaults_darwin.toml and defaults_linux.toml must be kept in sync with each
// other and with /config.example.toml at the project root -- same defaults,
// differing only in the OS-idiomatic path fields (state_dir, dest_dir_movies,
// dest_dir_shows).
//
//go:embed defaults_darwin.toml
var defaultConfigDarwin []byte

//go:embed defaults_linux.toml
var defaultConfigLinux []byte

func platformDefaultConfig() []byte {
	if runtime.GOOS == "darwin" {
		return defaultConfigDarwin
	}
	return defaultConfigLinux
}

const (
	// DefaultConfigSubpath is appended to the XDG config base directory
	// ($XDG_CONFIG_HOME when set to an absolute path, otherwise ~/.config)
	// to form the default config path.
	DefaultConfigSubpath = "mintmedia/config.toml"

	// DefaultConfigPathRel is the default config path relative to the user's
	// home directory, used when $XDG_CONFIG_HOME is unset, empty, or not
	// absolute.
	DefaultConfigPathRel = ".config/" + DefaultConfigSubpath

	// Defaults (opinionated for reliability).
	defaultDropSettleDuration    = 10 * time.Second
	defaultShutdownGraceDuration = 10 * time.Minute
	defaultShutdownForceTimeout  = 15 * time.Second

	// State file defaults (relative to state_dir unless absolute).
	defaultHistoryFile = "history.jsonl"

	defaultConsoleLevel = "INFO"
	defaultHistoryLevel = "WARN"
)

// tomlSyntaxError reports a TOML syntax error with the config path and the
// library's line/column-annotated snippet, while still wrapping the
// underlying error so errors.As(err, &toml.ParseError{}) keeps working.
type tomlSyntaxError struct {
	cfgPathAbs string
	err        error
	display    string
}

func (e *tomlSyntaxError) Error() string {
	return fmt.Sprintf("config error in %s:\n%s", e.cfgPathAbs, e.display)
}

func (e *tomlSyntaxError) Unwrap() error {
	return e.err
}

// Load reads TOML from disk, applies defaults, expands paths/env vars,
// validates, and returns both the raw Config and a Resolved view.
// An empty configPath selects the default location (see defaultConfigPath:
// $XDG_CONFIG_HOME/mintmedia/config.toml, or ~/.config/mintmedia/config.toml).
// The bool return value is true when no config file was found at the default
// path and a fresh one was written from the embedded defaults.
// An explicitly-provided configPath that does not exist is always an error.
func Load(configPath string) (*Config, *Resolved, bool, error) {
	usingDefault := strings.TrimSpace(configPath) == ""

	if usingDefault {
		p, err := defaultConfigPath()
		if err != nil {
			return nil, nil, false, err
		}
		configPath = p
	}

	cfgPathAbs, err := expandPath(configPath)
	if err != nil {
		return nil, nil, false, fmt.Errorf("expand config path: %w", err)
	}

	bootstrapped := false
	if usingDefault {
		if _, statErr := os.Stat(cfgPathAbs); os.IsNotExist(statErr) {
			if writeErr := writeDefaultConfig(cfgPathAbs); writeErr != nil {
				return nil, nil, false, writeErr
			}
			bootstrapped = true
		}
		// Non-IsNotExist stat errors fall through to DecodeFile for a useful error.
	}

	var cfg Config
	md, err := toml.DecodeFile(cfgPathAbs, &cfg)
	if err != nil {
		var parseErr toml.ParseError
		if errors.As(err, &parseErr) {
			return nil, nil, false, &tomlSyntaxError{cfgPathAbs: cfgPathAbs, err: err, display: parseErr.ErrorWithPosition()}
		}
		return nil, nil, false, formatConfigError(cfgPathAbs, err)
	}
	if unknown := formatUndecodedKeys(md.Undecoded()); len(unknown) > 0 {
		return nil, nil, false, formatConfigError(cfgPathAbs, fmt.Errorf("unknown config key(s): %s", strings.Join(unknown, ", ")))
	}
	// Deprecated: clipboard polling was removed. Detected via md rather than
	// zero-value checks on cfg.Clipboard, so a config that merely spells out
	// the (now no-op) defaults still gets flagged. Remove this check, the
	// Config.Clipboard field, and Resolved.ClipboardSectionDeprecated together
	// in the release after next.
	clipboardSectionPresent := md.IsDefined("clipboard")

	applyDefaults(&cfg)

	res, err := normalizeAndValidate(&cfg, cfgPathAbs)
	if err != nil {
		return nil, nil, false, err
	}
	res.ClipboardSectionDeprecated = clipboardSectionPresent

	return &cfg, res, bootstrapped, nil
}

// defaultConfigPath returns the config path to use when no --config value was
// given. Per the XDG Base Directory spec, $XDG_CONFIG_HOME is the base
// directory for user config when it holds an absolute path; an unset, empty,
// or relative value falls back to ~/.config. An explicit --config path is
// handled by Load before this is ever called, so it always wins.
func defaultConfigPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, DefaultConfigSubpath), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, DefaultConfigPathRel), nil
}

func applyDefaults(cfg *Config) {
	// System defaults
	if strings.TrimSpace(cfg.System.DoneNotificationMode) == "" {
		cfg.System.DoneNotificationMode = notify.DoneNotificationPerFile
	}
	if strings.TrimSpace(cfg.System.ShutdownGraceDuration) == "" {
		cfg.System.ShutdownGraceDuration = defaultShutdownGraceDuration.String()
	}
	if strings.TrimSpace(cfg.System.ShutdownForceTimeout) == "" {
		cfg.System.ShutdownForceTimeout = defaultShutdownForceTimeout.String()
	}

	// Watch defaults
	if strings.TrimSpace(cfg.Watch.DropSettleDuration) == "" {
		cfg.Watch.DropSettleDuration = defaultDropSettleDuration.String()
	}

	// Logging defaults
	if strings.TrimSpace(cfg.Logging.ConsoleLevel) == "" {
		cfg.Logging.ConsoleLevel = defaultConsoleLevel
	}
	if strings.TrimSpace(cfg.Logging.HistoryLevel) == "" {
		cfg.Logging.HistoryLevel = defaultHistoryLevel
	}
	if strings.TrimSpace(cfg.Logging.HistoryFile) == "" {
		cfg.Logging.HistoryFile = defaultHistoryFile
	}
}

// writeDefaultConfig writes the embedded defaults.toml to path,
// creating any missing parent directories.
func writeDefaultConfig(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	if err := os.WriteFile(path, platformDefaultConfig(), 0o600); err != nil {
		return fmt.Errorf("write default config: %w", err)
	}
	return nil
}

func formatUndecodedKeys(keys []toml.Key) []string {
	if len(keys) == 0 {
		return nil
	}
	candidates := make([]string, 0, len(keys))
	for _, key := range keys {
		parts := make([]string, 0, len(key))
		for _, part := range key {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			parts = append(parts, part)
		}
		if len(parts) == 0 {
			continue
		}
		candidates = append(candidates, strings.Join(parts, "."))
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.Strings(candidates)

	// Keep only the most specific keys to avoid redundant parent paths such
	// as both "legacy" and "legacy.error_dir".
	out := make([]string, 0, len(candidates))
	for i, key := range candidates {
		prefix := key + "."
		hasChild := false
		for j := i + 1; j < len(candidates); j++ {
			if strings.HasPrefix(candidates[j], prefix) {
				hasChild = true
				break
			}
		}
		if hasChild {
			continue
		}
		out = append(out, key)
	}
	return out
}
