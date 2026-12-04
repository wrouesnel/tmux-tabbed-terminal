package ui

import (
	"os"
	"path/filepath"

	"github.com/pkg/errors"
	"go.yaml.in/yaml/v4"

	"github.com/wrouesnel/tmux-tabbed-terminal/version"
)

// uiState holds choices made in the UI, such as which side the session list is on, so
// they last between runs. Unset fields fall back to the configuration file.
type uiState struct {
	SidebarRight       *bool `yaml:"sidebar-right,omitempty"`
	GroupByApplication *bool `yaml:"group-by-application,omitempty"`
	// Appearance is what was chosen in Preferences.
	Appearance AppearancePrefs `yaml:"appearance,omitempty"`
	// Pinned are the sessions listed at the top of the session list, in order.
	Pinned []PinnedSession `yaml:"pinned,omitempty"`
	// PinsCollapsed hides the pinned sessions under their heading.
	PinsCollapsed bool `yaml:"pins-collapsed,omitempty"`
	// HideUnavailablePins hides pinned sessions which aren't running.
	HideUnavailablePins bool `yaml:"hide-unavailable-pins,omitempty"`
	// ShelfShow is when windows' file shelves show, as chosen in Preferences: for new
	// files, always or never.
	ShelfShow *string `yaml:"shelf-show,omitempty"`
	// HideTabBar hides the tab bar.
	HideTabBar bool `yaml:"hide-tab-bar,omitempty"`
	// TabBarBottom puts the tab bar below the panes rather than above them.
	TabBarBottom *bool `yaml:"tab-bar-bottom,omitempty"`
	// SSHConfigFile is the ssh configuration file chosen in Preferences, "" for
	// ~/.ssh/config.
	SSHConfigFile *string `yaml:"ssh-config-file,omitempty"`
	// UseSystemTmux and DefaultShell are the tmux choices made in Preferences.
	UseSystemTmux *bool   `yaml:"use-system-tmux,omitempty"`
	DefaultShell  *string `yaml:"default-shell,omitempty"`
	// ControlMode is whether hosts are polled through a tmux control client, as chosen
	// in Preferences.
	ControlMode *bool `yaml:"control-mode,omitempty"`
	// UseAgent is whether remote hosts are reached through the agent, as chosen in
	// Preferences.
	UseAgent *bool `yaml:"use-agent,omitempty"`
	// Attention is what was chosen in Preferences for sessions that ask for attention.
	Attention AttentionPrefs `yaml:"attention,omitempty"`
	// Windows are the windows open when the application last closed, with their pages, to
	// open again at the next start.
	Windows []restoredWindow `yaml:"windows,omitempty"`
	// KeySetupDeclined are the hosts the user would rather log in to with a password
	// than be offered an ssh key for again.
	KeySetupDeclined []string `yaml:"key-setup-declined,omitempty"`
	// ClaudeHooksDeclined are the hosts not to offer Claude Code's hooks for again.
	ClaudeHooksDeclined []string `yaml:"claude-hooks-declined,omitempty"`
	// ResumableDeclined are the hosts not to warn again that their tmux server doesn't
	// survive a crash.
	ResumableDeclined []string `yaml:"resumable-declined,omitempty"`
}

// AttentionPrefs are the choices made in Preferences for sessions that ask for
// attention. Unset ones fall back to the configuration file.
type AttentionPrefs struct {
	MoveToTop *bool   `yaml:"move-to-top,omitempty"`
	Highlight *bool   `yaml:"highlight,omitempty"`
	TitleBar  *bool   `yaml:"title-bar,omitempty"`
	Bell      *bool   `yaml:"bell,omitempty"`
	Clear     *string `yaml:"clear,omitempty"`
	Notify    *bool   `yaml:"notify,omitempty"`
	// ClaudeHooks is AttentionConfig.ClaudeHooks.
	ClaudeHooks *bool `yaml:"claude-hooks,omitempty"`
}

// over returns cfg with the choices made applied.
func (p AttentionPrefs) over(cfg AttentionConfig) AttentionConfig {
	set := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	set(&cfg.MoveToTop, p.MoveToTop)
	set(&cfg.Highlight, p.Highlight)
	set(&cfg.TitleBar, p.TitleBar)
	set(&cfg.Bell, p.Bell)
	set(&cfg.Notify, p.Notify)
	set(&cfg.ClaudeHooks, p.ClaudeHooks)
	if p.Clear != nil {
		cfg.Clear = *p.Clear
	}
	return cfg
}

// PinnedSession is a session pinned to the top of the list. It's pinned by name rather
// than tmux's session ID, which changes when the tmux server restarts.
type PinnedSession struct {
	Host string `yaml:"host"`
	Name string `yaml:"name"`
}

// stateFile is where uiState is kept.
func stateFile() string {
	return filepath.Join(userDir("XDG_STATE_HOME", ".local", "state"), version.Name, "state.yml")
}

// loadState reads the UI state. A missing file is an empty state.
func loadState(path string) (uiState, error) {
	var st uiState
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	return st, errors.Wrapf(yaml.Unmarshal(data, &st), "parsing %s", path)
}

// saveState writes the UI state, replacing the file atomically.
func saveState(path string, st uiState) error {
	data, err := yaml.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { //nolint:mnd // owner only
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:mnd // owner only
		return err
	}
	return os.Rename(tmp, path)
}
