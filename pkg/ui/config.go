package ui

import (
	"time"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// Config configures the user interface. It is loaded from the configuration file.
type Config struct {
	Tmux       TmuxConfig       `yaml:"tmux"`
	Appearance AppearanceConfig `yaml:"appearance"`
	Activity   ActivityConfig   `yaml:"activity"`
	Sidebar    SidebarConfig    `yaml:"sidebar"`
	TabBar     TabBarConfig     `yaml:"tab-bar"`
	Clipboard  ClipboardConfig  `yaml:"clipboard"`
	Keyboard   KeyboardConfig   `yaml:"keyboard"`
	SSH        SSHConfig        `yaml:"ssh"`
	Links      LinksConfig      `yaml:"links"`
	Shelf      ShelfConfig      `yaml:"shelf"`
	Behaviour  BehaviourConfig  `yaml:"behaviour"`
	Attention  AttentionConfig  `yaml:"attention"`
	// Hosts are remote hosts whose sessions are listed, besides those added in the UI.
	Hosts []HostConfig `yaml:"hosts"`
}

// TmuxConfig selects the tmux server.
type TmuxConfig struct {
	// Binary is the tmux executable. Where the application was installed with a tmux of
	// its own, as on Windows, the default, "tmux", means that one.
	Binary string `yaml:"binary"`
	// UseSystemTmux runs the tmux in PATH rather than the one installed with the
	// application. Preferences changes it, and that choice is remembered.
	UseSystemTmux bool `yaml:"use-system-tmux"`
	// DefaultShell is the shell new sessions, windows and panes on this machine run, set
	// as tmux's default-shell. Empty leaves tmux's own setting, except that the tmux
	// installed with the application runs PowerShell. Preferences changes it, and that
	// choice is remembered.
	DefaultShell string `yaml:"default-shell"`
	// ControlMode sends polls, and other commands that only read, to a tmux control
	// client kept running for each host, on tmux 3.2 and later, rather than starting tmux
	// (or ssh) for each. Preferences changes it, and that choice is remembered.
	ControlMode bool `yaml:"control-mode"`
	// WarnNotResumable warns, in a pane of each host, when the host's tmux server
	// doesn't survive its own crash: when it isn't the resumable build of tmux, or has
	// resuming turned off.
	WarnNotResumable bool `yaml:"warn-not-resumable"`
	// SocketName selects a server by name, as with tmux -L.
	SocketName string `yaml:"socket-name"`
	// SocketPath selects a server by socket path, as with tmux -S.
	SocketPath string `yaml:"socket-path"`
}

// Client returns a tmux client for the configured server. useSystem picks the tmux in
// PATH over the one installed with the application.
func (c TmuxConfig) Client(useSystem bool) *tmux.Client {
	client := tmux.NewClient()
	client.Timeout = commandTimeout
	if c.Binary != "" {
		client.Binary = c.Binary
	}
	if bundled := bundledTmux(); bundled != "" && !useSystem && client.Binary == "tmux" {
		client.Binary = bundled
	}
	client.SocketName = c.SocketName
	client.SocketPath = c.SocketPath
	return client
}

// AppearanceConfig sets how terminals look. Settings left empty come from the default
// GNOME Terminal profile when UseGnomeTerminalProfile is set, and otherwise from the
// desktop's monospace font and the GTK theme.
type AppearanceConfig struct {
	// UseGnomeTerminalProfile reads font and colors from GNOME Terminal's default profile.
	UseGnomeTerminalProfile bool `yaml:"use-gnome-terminal-profile"`
	// Font is a Pango font description such as "Monospace 11".
	Font string `yaml:"font"`
	// Foreground and Background are colors such as "#d0cfcc".
	Foreground string `yaml:"foreground"`
	Background string `yaml:"background"`
	// Palette is either one built-in palette name (gnome, tango, linux, xterm, solarized)
	// or a list of 16 colors.
	Palette []string `yaml:"palette"`
	// BoldIsBright shows bold text in bright colors.
	BoldIsBright *bool `yaml:"bold-is-bright"`
	// ScrollbackLines is the terminal's own scrollback. tmux keeps the real history, so
	// this is only what scrolls off when tmux isn't drawing the alternate screen.
	ScrollbackLines int `yaml:"scrollback-lines"`
	// SidebarWidth is the initial width of the session list in pixels.
	SidebarWidth int `yaml:"sidebar-width"`
}

// ActivityConfig sets how session activity is detected.
type ActivityConfig struct {
	// PollInterval is how often tmux is asked for session state.
	PollInterval time.Duration `yaml:"poll-interval"`
	// Timeout is how long a session shows as busy after its last output.
	Timeout time.Duration `yaml:"timeout"`
}

// SidebarConfig sets how the session list is arranged.
type SidebarConfig struct {
	// GroupByApplication groups sessions by the program running in their current window.
	GroupByApplication bool `yaml:"group-by-application"`
	// GroupHold is how long a session must run a new program before it changes group.
	GroupHold time.Duration `yaml:"group-hold"`
	// Position is the side of the window the list is on: left or right. The button under
	// the list changes it, and that choice is remembered.
	Position string `yaml:"position"`
}

// TabBarConfig sets how the tab bar of tmux windows is arranged.
type TabBarConfig struct {
	// Position is where the bar is, above or below the panes: top or bottom. Preferences
	// changes it, and that choice is remembered.
	Position string `yaml:"position"`
}

// ClipboardConfig sets how the desktop clipboard follows tmux.
type ClipboardConfig struct {
	// FromTmux puts text copied in tmux, on any host, on the desktop clipboard: each new
	// paste buffer, as copy mode makes, and as programs make with OSC 52 when tmux's
	// set-clipboard option is on.
	FromTmux bool `yaml:"from-tmux"`
}

// LinksConfig sets what links in terminals do.
type LinksConfig struct {
	// ImagePreviews shows the image, or the start of the markdown or HTML file, a link
	// names, on this machine or a remote host, when the pointer rests on the link.
	ImagePreviews bool `yaml:"image-previews"`
}

// ShelfConfig sets the file shelf, which lists the images, markdown and HTML files a
// session mentions.
type ShelfConfig struct {
	// Show is when a window's shelf shows: "new-files" pops it up when its session
	// mentions a new file, and shows it for sessions with files; "always" shows it, even
	// when empty; "never" shows it only when its button is clicked. With "always" or
	// "never", its button's choice stays as sessions are switched. Preferences overrides
	// it.
	Show string `yaml:"show"`
}

// KeyboardConfig sets the keyboard shortcuts.
type KeyboardConfig struct {
	// Shortcuts replace the default shortcuts of actions. Keys are action names: those
	// with default shortcuts by their short name, such as paste or split-right, and any
	// action by its full name, such as win.save-scrollback. Values are GTK accelerators,
	// such as "<Control><Shift>v" or "<Shift>Insert". An empty list leaves the action
	// without a shortcut.
	Shortcuts map[string][]string `yaml:"shortcuts"`
}

// SSHConfig sets how remote hosts are reached with ssh.
type SSHConfig struct {
	// ConfigFile is the ssh client configuration this machine's ssh uses, as with ssh -F,
	// and which "Add Host" lists this machine's hosts from. Empty means ~/.ssh/config,
	// with the system's configuration too, as ssh reads them on its own. Preferences
	// changes it, and that choice is remembered.
	ConfigFile string `yaml:"config-file"`
	// AskForPassphrases shows a dialog when ssh needs to ask something to connect from
	// this machine, as for a key's passphrase, which can be remembered while the
	// application runs. Without it, ssh connects in BatchMode, so it needs keys without
	// passphrases or an agent holding them.
	AskForPassphrases bool `yaml:"ask-for-passphrases"`
	// Agent says whether remote hosts are reached through the application's agent, a
	// program it runs on the host over one ssh connection, which then carries every
	// command and terminal: "auto" uses it where ssh can't share one connection between
	// commands, as on Windows; "always" and "never" choose either way. Without it, ssh
	// shares one connection with ControlMaster where it can. Preferences changes it, and
	// that choice is remembered.
	Agent string `yaml:"agent"`
}

// Values of SSHConfig.Agent.
const (
	agentAuto   = "auto"
	agentAlways = "always"
	agentNever  = "never"
)

// BehaviourConfig sets what the application does on its own.
type BehaviourConfig struct {
	// CreateSessionOnStart creates a session when a window opens and there are none.
	CreateSessionOnStart bool `yaml:"create-session-on-start"`
	// NewSessionDirectory is where new sessions start when the current one's directory
	// isn't known. Empty means the home directory.
	NewSessionDirectory string `yaml:"new-session-directory"`
	// ConfirmKill asks before killing a session.
	ConfirmKill bool `yaml:"confirm-kill"`
	// RestoreWindows opens the windows open when the application last closed again at
	// the next start, with their pages and splits, on the same sessions, by name.
	RestoreWindows bool `yaml:"restore-windows"`
}

// AttentionConfig sets how sessions that ask for attention are shown. A program asks by
// setting the tmux option @ttt-attention on its window, as a Claude Code hook can.
// Preferences changes these, and those choices are remembered.
type AttentionConfig struct {
	// MoveToTop lists them at the top of the session list, under "Needs attention".
	MoveToTop bool `yaml:"move-to-top"`
	// Highlight marks them in the session list and on their panes.
	Highlight bool `yaml:"highlight"`
	// TitleBar says how many there are in the title bar.
	TitleBar bool `yaml:"title-bar"`
	// Bell takes a bell rung in a session, which tmux notes until the window is shown,
	// as asking for attention too.
	Bell bool `yaml:"bell"`
	// Clear is when a request is taken back: "typing" when a key is pressed in a pane
	// showing the session, "viewing" as soon as a focused window shows it. The program can
	// clear it too, and the pane's ✕ always does.
	Clear string `yaml:"clear"`
	// Notify sends a desktop notification for each new request while no window of the
	// application is focused.
	Notify bool `yaml:"notify"`
	// ClaudeHooks offers to set up Claude Code's hooks, on a host Claude is seen running
	// on and in each host's menu. Off, they're never offered or shown.
	ClaudeHooks bool `yaml:"claude-hooks"`
}

// Values of AttentionConfig.Clear.
const (
	clearOnTyping  = "typing"
	clearOnViewing = "viewing"
)

// Defaults for Config.
const (
	defaultPollInterval    = time.Second
	defaultActivityTimeout = 2 * time.Second
	defaultSidebarWidth    = 220
	defaultScrollback      = 1000
	defaultGroupHold       = 3 * time.Second
	// minPollInterval stops a bad config from spinning tmux processes continuously.
	minPollInterval = 100 * time.Millisecond
)

// DefaultConfig returns the default configuration.
func DefaultConfig() Config {
	return Config{
		Tmux: TmuxConfig{Binary: "tmux", ControlMode: true, WarnNotResumable: true},
		Appearance: AppearanceConfig{
			UseGnomeTerminalProfile: true,
			ScrollbackLines:         defaultScrollback,
			SidebarWidth:            defaultSidebarWidth,
		},
		Activity: ActivityConfig{
			PollInterval: defaultPollInterval,
			Timeout:      defaultActivityTimeout,
		},
		Sidebar: SidebarConfig{
			GroupByApplication: true,
			GroupHold:          defaultGroupHold,
			Position:           "left",
		},
		TabBar: TabBarConfig{
			Position: "top",
		},
		Clipboard: ClipboardConfig{
			FromTmux: true,
		},
		SSH: SSHConfig{
			AskForPassphrases: true,
			Agent:             agentAuto,
		},
		Links: LinksConfig{
			ImagePreviews: true,
		},
		Shelf: ShelfConfig{
			Show: shelfShowNewFiles,
		},
		Behaviour: BehaviourConfig{
			CreateSessionOnStart: true,
			ConfirmKill:          true,
			RestoreWindows:       true,
		},
		Attention: AttentionConfig{
			MoveToTop: true,
			Highlight: true,
			TitleBar:  true,
			Clear:     clearOnTyping,
			// Offered, and set up only when the user agrees.
			ClaudeHooks: true,
		},
	}
}
