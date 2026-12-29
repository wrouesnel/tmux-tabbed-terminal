// Package tmux talks to a tmux server through its command line interface.
//
// Every call runs one short-lived tmux process. State is read with format strings, so it
// doesn't depend on tmux's human-readable output.
package tmux

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/errors"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/agent"
)

// ErrNoSession is returned when a session that was asked for doesn't exist.
var ErrNoSession = errors.New("no such tmux session")

// fieldSep separates fields in format output. It's printable ASCII because tmux replaces
// control characters, such as tabs, with "_" when its locale isn't UTF-8, as is common
// over ssh.
const fieldSep = "^|^"

// Client runs tmux commands against one tmux server.
type Client struct {
	// Binary is the tmux executable. It is looked up in PATH if it isn't absolute.
	Binary string
	// SocketName selects a server by name, as with tmux -L.
	SocketName string
	// SocketPath selects a server by socket path, as with tmux -S. It wins over SocketName.
	SocketPath string
	// SSH, if set, runs tmux on another host. Binary and the socket settings then apply
	// to the remote tmux.
	SSH *SSH
	// Timeout bounds each command run with a context which has no deadline of its own,
	// if it isn't zero. A context without one costs nothing per command, where one with
	// a deadline is made for each: pollers, which run commands several times a second,
	// pass one and leave the limit to Timeout.
	Timeout time.Duration

	mu           sync.Mutex
	defaultShell string
	// version is the server's version as last asked, at versionAt.
	version   string
	versionAt time.Time
	// lastSnapshot is what the snapshot command's last output parsed to. Snapshots are
	// only read, so the same one can be returned again. spareOutput is the buffer the
	// next output is copied to: the snapshot before the last one's, which the next parse
	// doesn't look at.
	lastSnapshot *Snapshot
	spareOutput  []byte
	// spareSpans is, as spareOutput, where the next snapshot's sessions' places in the
	// output go, and useSnapshot takeSnapshot, made once.
	spareSpans  []sessionSpan
	useSnapshot func([]byte)

	// control is the control connection, if one is running, and controlRetryAt when to
	// try starting one again after one couldn't be.
	controlMu      sync.Mutex
	control        *controlConn
	controlRetryAt time.Time
	// running is control, for runningControl to read without controlMu, which is held
	// while one starts, and starting one asks ServerVersion, which reads it.
	running atomic.Pointer[controlConn]
	// serverExe, if set, is the server's own executable, run in Binary's place: see
	// checkServerExe.
	serverExe atomic.Pointer[string]
	// controlFailures counts control connections which failed to start in a row.
	controlFailures uint
	// controlOff turns control connections off.
	controlOff bool
}

// versionTTL is how long the server's version is taken as known. It changes only when
// the server is restarted, as with another tmux, so asking for it before each capture is
// a process spent for nothing.
const versionTTL = time.Minute

// SetDefaultShell sets the server's default-shell option each time a session or window
// is made, so that they and the panes split from them run shell. Empty leaves the option
// alone. It's safe to call while other calls are running.
func (c *Client) SetDefaultShell(shell string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.defaultShell = shell
}

// withDefaultShell puts setting the default shell, if one is set, before a command that
// makes a shell. tmux runs the two in order, starting the server first if it must.
func (c *Client) withDefaultShell(ctx context.Context, args []string) []string {
	c.mu.Lock()
	shell := c.defaultShell
	c.mu.Unlock()
	if shell == "" {
		return args
	}
	return append([]string{"set-option", "-g", "default-shell", c.ServerPath(ctx, shell), ";"}, args...)
}

// NewClient returns a client for the default tmux server.
func NewClient() *Client {
	return &Client{Binary: "tmux"}
}

// ServerArgs returns the arguments which select this client's server. They go before the
// tmux command.
func (c *Client) ServerArgs() []string {
	switch {
	case c.SocketPath != "":
		return []string{"-S", c.SocketPath}
	case c.SocketName != "":
		return []string{"-L", c.SocketName}
	default:
		return nil
	}
}

// binary returns the tmux executable to run.
func (c *Client) binary() string {
	if exe := c.serverExe.Load(); exe != nil {
		return *exe
	}
	return c.pathBinary()
}

// pathBinary returns Binary, the tmux executable to run but for checkServerExe.
func (c *Client) pathBinary() string {
	if c.Binary == "" {
		return "tmux"
	}
	return c.Binary
}

// tmuxArgv returns the tmux command line, as run on the host with the server. -u makes
// tmux use UTF-8 even when the locale doesn't say so, as over ssh without LANG.
func (c *Client) tmuxArgv(args ...string) []string {
	return c.argvWith(c.binary(), args...)
}

// PathArgv returns the tmux command line of tmux as Binary, the executable installed,
// rather than the one the server runs: see checkServerExe.
func (c *Client) PathArgv(args ...string) []string {
	return c.argvWith(c.pathBinary(), args...)
}

// argvWith returns the tmux command line, as run on the host with the server, of the
// tmux executable binary.
func (c *Client) argvWith(binary string, args ...string) []string {
	argv := []string{binary, "-u"}
	argv = append(argv, c.ServerArgs()...)
	return append(argv, args...)
}

// Argv returns the full command line to run the given tmux command on this client's
// server: tmux itself, or ssh running it on the remote host.
func (c *Client) Argv(args ...string) []string {
	if c.SSH != nil {
		return c.SSH.argv(false, c.tmuxArgv(args...))
	}
	return c.tmuxArgv(args...)
}

// AttachArgv returns the command line of a tmux client attached to session. For a remote
// server it's an interactive ssh, so ssh can prompt in the terminal if it needs to.
// features are terminal features, such as hyperlinks, which tmux should use for the
// client's terminal though its TERM doesn't say so. tmux before 3.2 has no -T for them:
// pass none there.
func (c *Client) AttachArgv(session string, features ...string) []string {
	args := attachArgs(session, features)
	if c.SSH != nil {
		return c.SSH.argv(true, c.tmuxArgv(args...))
	}
	return c.tmuxArgv(args...)
}

// attachArgs are the tmux arguments of a client attached to session, with features.
func attachArgs(session string, features []string) []string {
	args := []string{"attach-session", "-t", session}
	if len(features) > 0 {
		args = append([]string{"-T", strings.Join(features, ",")}, args...)
	}
	return args
}

// AttachThroughAgent starts a tmux client attached to session on a terminal on the remote
// server's route's first host, through its agent: the client itself there, or the ssh of
// the hops after it. It returns nil, and no error, if the route has no agent, when the
// caller runs AttachArgv's command instead. env is the terminal's environment, such as
// TERM.
func (c *Client) AttachThroughAgent(ctx context.Context, session string, features []string,
	env map[string]string) (*agent.Terminal, error) {
	if c.SSH == nil {
		return nil, nil
	}
	ctx, cancel, err := c.SSH.connect(ctx)
	defer cancel()
	if err != nil {
		return nil, err
	}
	_, ac := c.SSH.agentClient()
	if ac == nil {
		return nil, nil
	}
	argv := c.SSH.innerArgv(true, false, c.tmuxArgv(attachArgs(session, features)...))
	// The terminal outlives ctx, which only limits how long it has to start.
	return ac.Attach(context.WithoutCancel(ctx), argv, agent.TerminalOptions{Cols: 80, Rows: 24, Env: env}) //nolint:mnd // until the widget says
}

// SupportsHyperlinks reports whether a tmux version, as ServerVersion returns it, passes
// OSC 8 hyperlinks through to terminals with the hyperlinks feature, as tmux 3.4 and later
// do. Unreleased and unrecognised versions don't count.
func SupportsHyperlinks(version string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(strings.TrimSpace(version), "%d.%d", &major, &minor); err != nil {
		return false
	}
	return major > 3 || (major == 3 && minor >= 4) //nolint:mnd // tmux 3.4
}

// HasPaneOptions reports whether a tmux version, as ServerVersion returns it, has pane
// options, as tmux 3.0 and later do. Unreleased and unrecognised versions, such as
// next-3.6, are taken to.
func HasPaneOptions(version string) bool {
	var major int
	if _, err := fmt.Sscanf(strings.TrimSpace(version), "%d.", &major); err != nil {
		return true
	}
	return major >= 3 //nolint:mnd // tmux 3.0
}

// Remote reports whether the server is on another host.
func (c *Client) Remote() bool {
	return c.SSH != nil
}

// Environ returns env without the variables which make tmux think it's running inside
// another tmux client. tmux refuses to attach when TMUX is set.
func Environ(env []string) []string {
	result := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			continue
		}
		result = append(result, kv)
	}
	return result
}

// run runs a tmux command and returns its standard output.
func (c *Client) run(ctx context.Context, args ...string) (string, error) {
	return c.runUsing(ctx, nil, args...)
}

// runUsing is run, giving the output to use, if it isn't nil, instead of returning it.
// The output is only good until use returns. To keep allocations down on long runs,
// polls read it where it is, without a copy.
func (c *Client) runUsing(ctx context.Context, use func([]byte), args ...string) (string, error) {
	if out, ran, err := c.runControl(ctx, args, use); ran {
		return out, err
	}
	return c.runDirect(ctx, use, args...)
}

// runDirect is runUsing without the control connection: tmux run as a process, or
// through the agent.
func (c *Client) runDirect(ctx context.Context, use func([]byte), args ...string) (string, error) {
	return c.runArgv(ctx, use, c.tmuxArgv(args...), args)
}

// runArgv runs the command line inner on the host with the server, the tmux command args,
// as runDirect does.
func (c *Client) runArgv(ctx context.Context, use func([]byte), inner, args []string) (string, error) {
	if _, ok := ctx.Deadline(); !ok && c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	if c.SSH != nil {
		var cancel context.CancelFunc
		var err error
		ctx, cancel, err = c.SSH.connect(ctx)
		defer cancel()
		if err != nil {
			return "", err
		}
	}
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	var err error
	if ran, agentErr := c.runThroughAgent(ctx, stdout, stderr, inner); ran {
		err = agentErr
	} else {
		argv := inner
		if c.SSH != nil {
			argv = c.SSH.argv(false, inner)
		}
		cmd := Command(ctx, argv)
		cmd.Env = Environ(os.Environ())
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		err = cmd.Run()
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if exe := c.serverExe.Load(); exe != nil && *exe == inner[0] && !isNoSessionError(msg) && c.serverExe.CompareAndSwap(exe, nil) {
			// The server it was may have ended: use Binary until the version's asked again.
			c.mu.Lock()
			c.versionAt = time.Time{}
			c.mu.Unlock()
		}
		if c.SSH != nil && !isNoServerError(msg) && !isNoSessionError(msg) {
			// Maybe a connection on the way dropped: check the masters next time.
			c.SSH.resetMasters()
		}
		if isNoSessionError(msg) {
			return "", errors.Wrap(ErrNoSession, msg)
		}
		return "", errors.Wrapf(err, "tmux %s: %s", strings.Join(args, " "), msg)
	}
	if use != nil {
		use(stdout.Bytes())
		return "", nil
	}
	return stdout.String(), nil
}

// runThroughAgent runs the command line inner, a tmux command, through the agent of a
// remote server's route, if it has one running, writing its output to stdout and stderr. It reports whether it did.
func (c *Client) runThroughAgent(ctx context.Context, stdout, stderr io.Writer, inner []string) (bool, error) {
	if c.SSH == nil {
		return false, nil
	}
	root, ac := c.SSH.agentClient()
	if ac == nil {
		return false, nil
	}
	res, err := ac.Run(ctx, c.SSH.innerArgv(false, false, inner), nil)
	if err != nil {
		root.agentFailed(ac, err)
		return true, errors.Wrap(err, "running tmux through the agent")
	}
	_, _ = stdout.Write(res.Stdout)
	_, _ = stderr.Write(res.Stderr)
	return true, res.Err()
}

// isNoServerError reports whether tmux's stderr says no server is running. That means
// there are no sessions, which isn't an error for this program.
func isNoServerError(msg string) bool {
	return strings.Contains(msg, "no server running") ||
		strings.Contains(msg, "error connecting to") ||
		strings.Contains(msg, "server exited unexpectedly")
}

// isNoSessionError reports whether tmux's stderr says a session doesn't exist.
func isNoSessionError(msg string) bool {
	return strings.Contains(msg, "can't find session") || strings.Contains(msg, "session not found")
}

// Window is one tmux window.
type Window struct {
	ID     string
	Index  int
	Name   string
	Active bool
	// Activity is when the window last had output.
	Activity time.Time
	// Command is the command running in the window's active pane.
	Command string
	// Path is the working directory of the window's active pane.
	Path string
	// PaneID is the ID of the window's active pane, such as %3.
	PaneID string
	// AlternateScreen is set when the active pane's program uses the alternate screen,
	// as full-screen programs such as vim and less do.
	AlternateScreen bool
	// MouseReporting is set when the active pane's program has asked for mouse events.
	MouseReporting bool
	// InMode is set when the active pane is in a mode, such as copy mode.
	InMode bool
	// Scroll is the active pane's history and scroll position. Its history is 0 unless
	// the session is attached, as it is to be shown in a pane.
	Scroll ScrollState
	// Panes is how many panes the window has, and Width how many columns it is wide.
	Panes int
	Width int
	// Bell is set when a bell rang in the window and tmux hasn't cleared it, which it
	// does once a client shows the window.
	Bell bool
	// Attention is what the window's program asked for attention with, by setting the
	// user option @ttt-attention on the window, its active pane or its session, or "".
	Attention string
	// Title is the title of the window's active pane.
	Title string
}

// Session is one tmux session.
type Session struct {
	ID      string
	Name    string
	Created time.Time
	// Attached is the number of clients attached to the session.
	Attached int
	// Windows are the session's windows, in index order. They may be shared with the
	// last snapshot's session, if they haven't changed: like the rest of a snapshot,
	// they're only read.
	Windows []Window
}

// Activity is when any window in the session last had output.
func (s *Session) Activity() time.Time {
	var latest time.Time
	for _, w := range s.Windows {
		if w.Activity.After(latest) {
			latest = w.Activity
		}
	}
	return latest
}

// Attention returns what the session asked for attention with: the request of its
// current window, or else of its first window with one. It's "" if none has.
func (s *Session) Attention() string {
	if w := s.ActiveWindow(); w != nil && w.Attention != "" {
		return w.Attention
	}
	for i := range s.Windows {
		if s.Windows[i].Attention != "" {
			return s.Windows[i].Attention
		}
	}
	return ""
}

// Bell reports whether a bell rang in any of the session's windows, and tmux hasn't
// cleared it.
func (s *Session) Bell() bool {
	for i := range s.Windows {
		if s.Windows[i].Bell {
			return true
		}
	}
	return false
}

// ActiveWindow returns the session's current window, or nil if it has none.
func (s *Session) ActiveWindow() *Window {
	for i := range s.Windows {
		if s.Windows[i].Active {
			return &s.Windows[i]
		}
	}
	return nil
}

// ClientInfo is one client attached to the server.
type ClientInfo struct {
	TTY       string
	SessionID string
}

// Snapshot is the state of the tmux server at one moment.
type Snapshot struct {
	// Sessions may be shared with the last snapshot, if they haven't changed.
	Sessions []*Session
	Clients  []ClientInfo
	// Buffer is the newest paste buffer, or nil if there are none.
	Buffer *Buffer

	// out is the output the snapshot was parsed from, and spans where each session's
	// lines are in it, for the next snapshot to tell what changed. out isn't the
	// snapshot's own: it may be overwritten once the snapshot isn't the latest.
	out   []byte
	spans []sessionSpan
}

// sessionSpan is where a session's line and window lines are in a snapshot's output.
// merged is set if its windows weren't listed together, so can't be compared as one.
type sessionSpan struct {
	line, windows snapshotLine
	merged        bool
}

// Buffer is a tmux paste buffer, as copy mode makes.
type Buffer struct {
	Name string
	// Created is when the buffer was made. tmux before 3.1 doesn't say: it's zero there.
	Created time.Time
	// Size is the buffer's length in bytes.
	Size int
}

// NewerThan reports whether b was made after old: later, or in the same second under
// another name. Without creation times, as before tmux 3.1, any other name is newer.
func (b *Buffer) NewerThan(old *Buffer) bool {
	switch {
	case old == nil:
		return true
	case b.Created.After(old.Created):
		return true
	case b.Created.Before(old.Created):
		return false
	}
	return b.Name != old.Name
}

// Session returns the session with the given ID, or nil. The snapshot may be nil.
func (s *Snapshot) Session(id string) *Session {
	if s == nil {
		return nil
	}
	for _, sess := range s.Sessions {
		if sess.ID == id {
			return sess
		}
	}
	return nil
}

// ClientSession returns the ID of the session the client on tty is showing, or "".
func (s *Snapshot) ClientSession(tty string) string {
	for _, c := range s.Clients {
		if c.TTY == tty {
			return c.SessionID
		}
	}
	return ""
}

// Format strings for the snapshot. Each line starts with a record type so one tmux
// invocation can return sessions, windows and clients together.
//
//nolint:gochecknoglobals
var (
	sessionFormat = strings.Join([]string{
		"S", "#{session_id}", "#{session_name}", "#{session_created}", "#{session_attached}",
	}, fieldSep)
	windowFormat = strings.Join([]string{
		"W", "#{session_id}", "#{window_id}", "#{window_index}", "#{window_active}",
		"#{window_activity}", "#{pane_current_command}", "#{window_name}", "#{pane_current_path}",
		"#{pane_id}", "#{alternate_on}", "#{mouse_any_flag}", "#{pane_in_mode}",
		historyFormat, "#{pane_height}", "#{scroll_position}", "#{window_panes}", "#{window_width}",
		"#{window_bell_flag}", "#{" + AttentionOption + "}", "#{pane_title}",
	}, fieldSep)
	// historyFormat is a window's history size, for the scrollbar of a pane showing its
	// session, so only for attached sessions, and 0 for others. A busy pane's history
	// grows on every poll: reported for every session, it made a busy session that
	// isn't shown, and so the snapshot, change on every poll, where otherwise its
	// activity changes once a second.
	historyFormat = "#{?session_attached,#{history_size},0}"
	clientFormat  = strings.Join([]string{"C", "#{client_tty}", "#{session_id}", "#{client_flags}"}, fieldSep)
	bufferFormat  = strings.Join([]string{"B", "#{buffer_name}", "#{buffer_created}", "#{buffer_size}"}, fieldSep)

	// snapshotArgs is the snapshot command. It's made once, not for every poll, to keep
	// allocations down on long runs: it's only read.
	snapshotArgs = []string{
		"list-sessions", "-F", sessionFormat, ";",
		"list-windows", "-a", "-F", windowFormat, ";",
		"list-clients", "-F", clientFormat, ";",
		// Newest first.
		"list-buffers", "-F", bufferFormat,
	}
)

// Snapshot reads every session, window and client on the server. A server which isn't
// running has no sessions. The snapshot may be the one returned last time, when nothing
// changed, so it must not be modified.
func (c *Client) Snapshot(ctx context.Context) (*Snapshot, error) {
	c.mu.Lock()
	if c.useSnapshot == nil {
		// It's made once, not for every poll, to keep allocations down on long runs.
		c.useSnapshot = c.takeSnapshot
	}
	use := c.useSnapshot
	c.mu.Unlock()
	_, err := c.runUsing(ctx, use, snapshotArgs...)
	if err != nil {
		if isNoServerError(err.Error()) {
			return &Snapshot{}, nil
		}
		return nil, err
	}
	// It's the one this call took, or a newer one if another call has since.
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastSnapshot, nil
}

// takeSnapshot parses the snapshot command's output, unless it's the same as last time:
// most polls find nothing new, and then the last snapshot is the same, and parsing it
// again would only make garbage. Otherwise what's the same is shared with it.
func (c *Client) takeSnapshot(out []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := c.lastSnapshot
	if last != nil && bytes.Equal(out, last.out) {
		return
	}
	// The snapshot keeps the output it's parsed from, and where its sessions are in it,
	// for the next to compare with, so the output is copied out of the connection's
	// buffer. The snapshot before the last one's buffers are used again, which the
	// next parse doesn't look at, to keep allocations down on long runs.
	next := append(c.spareOutput[:0], out...)
	spans := c.spareSpans
	if last != nil {
		c.spareOutput, c.spareSpans = last.out, last.spans
	}
	c.lastSnapshot = parseSnapshotInto(next, spans, last)
}

// parseUnix parses a decimal unix timestamp, returning the zero time if it's invalid.
func parseUnix(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	secs, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return unixTime(secs)
}

// unixTime returns the time of a unix timestamp, or the zero time for 0, which tmux
// prints for times it doesn't know.
func unixTime(secs int64) time.Time {
	if secs == 0 {
		return time.Time{}
	}
	return time.Unix(secs, 0)
}

// programName shortens a Windows program's path, such as C:\\Windows\\System32\\cmd.exe,
// to its name, cmd. A Cygwin or MSYS2 tmux gives such paths, with their backslashes
// escaped, as the command of a pane running a Windows program, and names its window
// after it. Anything else is returned unchanged.
func programName[T string | []byte](s T) T {
	if len(s) < len(`C:\.exe`) || s[1] != ':' || s[2] != '\\' || !strings.EqualFold(string(s[len(s)-len(".exe"):]), ".exe") {
		return s
	}
	start := len(s)
	for start > 0 && s[start-1] != '\\' {
		start--
	}
	return s[start : len(s)-len(".exe")]
}

// ParseSnapshot parses the output of the snapshot command. Malformed lines are skipped.
func ParseSnapshot(out string) *Snapshot {
	return parseSnapshot([]byte(out), nil)
}

// snapshotLine is a line of the snapshot command's output, as offsets into it.
type snapshotLine struct{ start, end int }

// windowGroup is a run of window lines of one session in the snapshot's output.
type windowGroup struct {
	session    snapshotLine
	start, end int
	count      int
}

// Line prefixes of the snapshot command's output.
//
//nolint:gochecknoglobals // constants, as bytes
var (
	sessionPrefix = []byte("S" + fieldSep)
	windowPrefix  = []byte("W" + fieldSep)
	clientPrefix  = []byte("C" + fieldSep)
	bufferPrefix  = []byte("B" + fieldSep)
	separator     = []byte(fieldSep)
	newline       = []byte("\n")
)

// parseSnapshot parses the output of the snapshot command, sharing with prev, the last
// snapshot, if it isn't nil, whatever is as it was. The snapshot keeps out, to compare
// the next one's output with: it mustn't change while the snapshot may be a parse's prev.
//
// It's written to keep allocations down on long runs with many sessions. Busy sessions
// change the output on almost every poll, as their history grows, so it's parsed
// several times a second. It's read from the output's bytes, compared with the last
// output's. A session whose lines are as they were is the last snapshot's own, and one
// whose window lines are shares their windows: snapshots are only read. A window that
// changed keeps the last one's strings for the fields that didn't, and the sessions and
// windows that changed are made together. So a poll makes a handful of objects, and
// strings only for text that changed, however many sessions there are or changed.
func parseSnapshot(out []byte, prev *Snapshot) *Snapshot {
	return parseSnapshotInto(out, nil, prev)
}

// parseSnapshotInto is parseSnapshot, appending where the sessions' lines are to spans,
// whose contents aren't needed.
func parseSnapshotInto(out []byte, spans []sessionSpan, prev *Snapshot) *Snapshot {
	// Where the lines are, gathered first: room for the usual numbers is kept on the
	// stack.
	var (
		sessionBuf [stackSessions]snapshotLine
		groupBuf   [stackSessions]windowGroup
		monitorBuf [8][]byte
		fieldBuf   [windowFields][]byte
	)
	sessions, groups, monitors := sessionBuf[:0], groupBuf[:0], monitorBuf[:0]
	clients := 0
	var buffer []byte
	for offset := 0; offset < len(out); {
		line, _, _ := bytes.Cut(out[offset:], newline)
		at := snapshotLine{offset, offset + len(line)}
		offset += len(line) + 1
		switch {
		case bytes.HasPrefix(line, sessionPrefix):
			sessions = append(sessions, at)
		case bytes.HasPrefix(line, windowPrefix):
			fields := splitFieldBytes(line, fieldBuf[:0])
			if len(fields) < windowFields {
				continue
			}
			id := snapshotLine{at.start + len(windowPrefix), at.start + len(windowPrefix) + len(fields[1])}
			if n := len(groups); n > 0 && groups[n-1].end+1 == at.start &&
				bytes.Equal(out[groups[n-1].session.start:groups[n-1].session.end], fields[1]) {
				groups[n-1].end = at.end
				groups[n-1].count++
			} else {
				groups = append(groups, windowGroup{session: id, start: at.start, end: at.end, count: 1})
			}
		case bytes.HasPrefix(line, clientPrefix):
			fields := splitFieldBytes(line, fieldBuf[:0:4])
			if len(fields) < 3 { //nolint:mnd // C, tty, session
				continue
			}
			if len(fields) > 3 && monitorFlagBytes(fields[3]) {
				monitors = append(monitors, fields[2])
				continue
			}
			clients++
		case bytes.HasPrefix(line, bufferPrefix):
			// Buffers are listed newest first: keep the first.
			if buffer == nil {
				buffer = line
			}
		}
	}

	// What's changed is found first, so that what changed can be made together.
	var (
		groupForBuf [stackSessions]int
		planBuf     [stackSessions]sessionPlan
	)
	groupFor := assignGroups(groupForBuf[:0], out, sessions, groups)
	plans := planBuf[:0]
	changed, changedWindows := 0, 0
	for i, at := range sessions {
		line := out[at.start:at.end]
		fields := splitFieldBytes(line, fieldBuf[:0])
		if len(fields) < 5 { //nolint:mnd // S, id, name, created, attached
			continue
		}
		plan := sessionPlan{span: sessionSpan{line: at, merged: groupFor[i] == -2}, group: groupFor[i]}
		plan.attached = atoiBytes(fields[4])
		for _, m := range monitors {
			if plan.attached > 0 && bytes.Equal(m, fields[1]) {
				plan.attached--
			}
		}
		if plan.group >= 0 {
			plan.span.windows = snapshotLine{groups[plan.group].start, groups[plan.group].end}
		}
		plan.was = prev.sessionIndex(len(plans), fields[1])
		if plan.was >= 0 {
			was := prev.spans[plan.was]
			plan.sameLine = bytes.Equal(prev.text(was.line), line)
			plan.sameWindows = !was.merged && !plan.span.merged &&
				bytes.Equal(prev.text(was.windows), out[plan.span.windows.start:plan.span.windows.end])
		}
		if !plan.same(prev) {
			changed++
			if !plan.sameWindows && plan.group >= 0 {
				changedWindows += groups[plan.group].count
			}
		}
		plans = append(plans, plan)
	}

	snap := newSnapshot(len(plans))
	snap.out, snap.spans = out, spans[:0]
	if cap(snap.spans) < len(plans) {
		snap.spans = make([]sessionSpan, 0, len(plans))
	}
	made, windows := newSessions(changed, changedWindows)
	for _, plan := range plans {
		snap.spans = append(snap.spans, plan.span)
		if plan.same(prev) {
			// Nothing about it changed.
			snap.Sessions = append(snap.Sessions, prev.Sessions[plan.was])
			continue
		}
		var was *Session
		var old []Window
		if plan.was >= 0 {
			was = prev.Sessions[plan.was]
			old = was.Windows
		}
		s := &made[0]
		made = made[1:]
		parseSession(s, out[plan.span.line.start:plan.span.line.end], was, plan.sameLine)
		s.Attached = plan.attached
		switch {
		case plan.span.merged:
			id := sessionID(out[plan.span.line.start:plan.span.line.end])
			for _, g := range groups {
				if bytes.Equal(out[g.session.start:g.session.end], id) {
					s.Windows = parseWindows(s.Windows, out[g.start:g.end], old)
				}
			}
			slices.SortStableFunc(s.Windows, compareWindowIndex)
		case plan.sameWindows:
			s.Windows = was.Windows
		case plan.group >= 0:
			n := len(windows)
			windows = parseWindows(windows, out[plan.span.windows.start:plan.span.windows.end], old)
			s.Windows = windows[n:len(windows):len(windows)]
		}
		snap.Sessions = append(snap.Sessions, s)
	}

	if clients > 0 {
		snap.Clients = parseClients(out, prev, clients)
	}
	if buffer != nil {
		snap.Buffer = prev.buffer(buffer)
	}
	return snap
}

// newSnapshot makes a snapshot with room for n sessions. The usual numbers of sessions
// are made with the snapshot, in one object rather than two: a busy session changes the
// snapshot several times a second.
func newSnapshot(n int) *Snapshot {
	switch {
	case n == 0:
		return &Snapshot{}
	case n <= 16: //nolint:mnd // size classes
		b := new(struct {
			snap     Snapshot
			sessions [16]*Session
		})
		b.snap.Sessions = b.sessions[:0:n]
		return &b.snap
	case n <= 64: //nolint:mnd // size classes
		b := new(struct {
			snap     Snapshot
			sessions [64]*Session
		})
		b.snap.Sessions = b.sessions[:0:n]
		return &b.snap
	case n <= 256: //nolint:mnd // size classes
		b := new(struct {
			snap     Snapshot
			sessions [256]*Session
		})
		b.snap.Sessions = b.sessions[:0:n]
		return &b.snap
	}
	return &Snapshot{Sessions: make([]*Session, 0, n)}
}

// newSessions makes room for the sessions and windows a snapshot changed: n sessions, to
// fill, and windows to append. The usual numbers, a busy session or two, are made in one
// object rather than two. A session keeps its windows alive anyway, so the others in the
// object are held little longer.
func newSessions(sessions, windows int) ([]Session, []Window) {
	switch {
	case sessions == 0:
		return nil, nil
	case sessions <= 2 && windows <= 4: //nolint:mnd // size classes
		b := new(struct {
			sessions [2]Session
			windows  [4]Window
		})
		return b.sessions[:sessions:sessions], b.windows[:0:windows]
	case sessions <= 8 && windows <= 16: //nolint:mnd // size classes
		b := new(struct {
			sessions [8]Session
			windows  [16]Window
		})
		return b.sessions[:sessions:sessions], b.windows[:0:windows]
	}
	made := make([]Session, sessions)
	if windows == 0 {
		return made, nil
	}
	return made, make([]Window, 0, windows)
}

// sessionPlan is what parseSnapshot found about a session before making it: where its
// lines are, its group of windows as assignGroups gives it, its count of attached
// clients, its index in the last snapshot, or -1, and whether its line and its windows'
// lines are as they were there.
type sessionPlan struct {
	span                  sessionSpan
	group, attached, was  int
	sameLine, sameWindows bool
}

// same reports whether the session is as it was in prev.
func (p *sessionPlan) same(prev *Snapshot) bool {
	return p.sameLine && p.sameWindows && prev.Sessions[p.was].Attached == p.attached
}

// text returns the text of a line of the snapshot's output.
func (s *Snapshot) text(at snapshotLine) []byte { return s.out[at.start:at.end] }

// parseClients returns the clients in the snapshot's output, of which there are n,
// sharing prev's if they're the same.
func parseClients(out []byte, prev *Snapshot, n int) []ClientInfo {
	var fieldBuf [4][]byte
	same := prev != nil && len(prev.Clients) == n
	var list []ClientInfo
	k := 0
	for offset := 0; offset < len(out); {
		line, _, _ := bytes.Cut(out[offset:], newline)
		offset += len(line) + 1
		if !bytes.HasPrefix(line, clientPrefix) {
			continue
		}
		fields := splitFieldBytes(line, fieldBuf[:0])
		if len(fields) < 3 || (len(fields) > 3 && monitorFlagBytes(fields[3])) { //nolint:mnd // C, tty, session
			continue
		}
		c := prev.client(fields[1], fields[2])
		if same {
			if k < n && prev.Clients[k] == c {
				k++
				continue
			}
			same = false
			list = append(make([]ClientInfo, 0, n), prev.Clients[:k]...)
		} else if list == nil {
			list = make([]ClientInfo, 0, n)
		}
		list = append(list, c)
	}
	if same {
		return prev.Clients
	}
	return list
}

// stackSessions is how many sessions' lines a snapshot is parsed with room for on the
// stack. More are read all the same.
const stackSessions = 128

// assignGroups appends to dst, for each session, the index of the group of its windows,
// -1 if it has none, or -2 if it has more than one, which isn't how tmux lists them.
//
// tmux lists windows in the order it lists sessions, each session's together, so the
// groups are matched to the sessions in order. Only if that doesn't account for every
// group is each session looked for in all of them: matching every pair on every poll
// would grow with the square of the sessions.
func assignGroups(dst []int, out []byte, sessions []snapshotLine, groups []windowGroup) []int {
	is := func(g windowGroup, id []byte) bool { return bytes.Equal(out[g.session.start:g.session.end], id) }
	start := len(dst)
	next := 0
	for _, at := range sessions {
		id := sessionID(out[at.start:at.end])
		if next < len(groups) && is(groups[next], id) {
			dst = append(dst, next)
			next++
		} else {
			dst = append(dst, -1)
		}
	}
	if next == len(groups) {
		// Every group went to a session in turn: as IDs are unique, none has two.
		return dst
	}
	for i, at := range sessions {
		id := sessionID(out[at.start:at.end])
		dst[start+i] = -1
		for j, g := range groups {
			if !is(g, id) {
				continue
			}
			if dst[start+i] != -1 {
				dst[start+i] = -2
				break
			}
			dst[start+i] = j
		}
	}
	return dst
}

// sessionID returns the ID field of a session's line.
func sessionID(line []byte) []byte {
	_, rest, _ := bytes.Cut(line, separator)
	id, _, _ := bytes.Cut(rest, separator)
	return id
}

// parseSession fills in s from its line, keeping was's strings, the session's in the
// last snapshot, where they're the same. was may be nil.
//
//nolint:mnd // field counts are fixed by the format strings
func parseSession(s *Session, line []byte, was *Session, sameLine bool) {
	switch {
	case sameLine:
		s.ID, s.Name, s.Created = was.ID, was.Name, was.Created
	case was != nil:
		var buf [5][]byte
		fields := splitFieldBytes(line, buf[:0])
		s.ID, s.Name = was.ID, reuse(fields[2], was.Name)
		s.Created = unixTime(int64(atoiBytes(fields[3])))
	default:
		var buf [5]string
		fields := splitFields(string(line), buf[:0])
		s.ID, s.Name, s.Created = fields[1], fields[2], parseUnix(fields[3])
	}
}

// parseWindows appends the windows of window lines to windows, in index order, keeping
// the strings of old, the session's windows in the last snapshot, where they're the same.
func parseWindows(windows []Window, lines []byte, old []Window) []Window {
	var buf [windowFields][]byte
	start := len(windows)
	for rest := lines; len(rest) > 0; {
		var line []byte
		line, rest, _ = bytes.Cut(rest, newline)
		fields := splitFieldBytes(line, buf[:0])
		if len(fields) != windowFields {
			continue
		}
		if was := windowWithID(old, len(windows)-start, fields[2]); was != nil {
			windows = append(windows, parseWindowAfter(fields, was))
			continue
		}
		// A new window's strings are made together.
		var strs [windowFields]string
		windows = append(windows, parseWindow(splitFields(string(line), strs[:0])))
	}
	if !slices.IsSortedFunc(windows[start:], compareWindowIndex) {
		slices.SortStableFunc(windows[start:], compareWindowIndex)
	}
	return windows
}

// windowWithID returns the window of windows with an ID, looking first at index i, where
// it usually is, or nil.
func windowWithID(windows []Window, i int, id []byte) *Window {
	if i < len(windows) && windows[i].ID == string(id) {
		return &windows[i]
	}
	for j := range windows {
		if windows[j].ID == string(id) {
			return &windows[j]
		}
	}
	return nil
}

// reuse returns old if it's the text of b, or else b as a new string.
func reuse(b []byte, old string) string {
	if string(b) == old {
		return old
	}
	return string(b)
}

// sessionIndex returns the index of the snapshot's session with an ID, looking first at
// index i, where it usually is, or -1. The snapshot may be nil.
func (s *Snapshot) sessionIndex(i int, id []byte) int {
	if s == nil {
		return -1
	}
	if i < len(s.Sessions) && s.Sessions[i].ID == string(id) {
		return i
	}
	for j, sess := range s.Sessions {
		if sess.ID == string(id) {
			return j
		}
	}
	return -1
}

// client returns a client with a tty and session, using the snapshot's strings if it
// has the same client. The snapshot may be nil.
func (s *Snapshot) client(tty, session []byte) ClientInfo {
	if s != nil {
		for _, c := range s.Clients {
			if c.TTY == string(tty) && c.SessionID == string(session) {
				return c
			}
		}
	}
	return ClientInfo{TTY: string(tty), SessionID: string(session)}
}

// buffer returns the buffer of a buffer line, the snapshot's own if it's the same. The
// snapshot may be nil.
//
//nolint:mnd // field counts are fixed by the format strings
func (s *Snapshot) buffer(line []byte) *Buffer {
	var buf [4][]byte
	fields := splitFieldBytes(line, buf[:0])
	if len(fields) < 4 {
		return nil
	}
	created, size := atoiBytes(fields[2]), atoiBytes(fields[3])
	if s != nil && s.Buffer != nil && s.Buffer.Name == string(fields[1]) && s.Buffer.Size == size &&
		s.Buffer.Created.Equal(unixTime(int64(created))) {
		return s.Buffer
	}
	return &Buffer{Name: string(fields[1]), Created: unixTime(int64(created)), Size: size}
}

// compareWindowIndex orders windows by index.
func compareWindowIndex(a, b Window) int { return cmp.Compare(a.Index, b.Index) }

// parseWindow parses the fields of a window's line.
func parseWindow(fields []string) Window {
	return Window{
		ID:       fields[2],
		Index:    atoi(fields[3]),
		Active:   fields[4] == "1",
		Activity: parseUnix(fields[5]),
		Command:  programName(fields[6]),
		Name:     programName(fields[7]),
		Path:     fields[8],
		PaneID:   fields[9],
		// tmux prints 1 for set flags.
		AlternateScreen: fields[10] == "1",
		MouseReporting:  fields[11] == "1",
		InMode:          fields[12] == "1",
		Scroll:          parseScroll(fields[13], fields[14], fields[15]),
		Panes:           atoi(fields[16]),
		Width:           atoi(fields[17]),
		Bell:            fields[18] == "1",
		Attention:       fields[19],
		// The title may contain the separator: splitFields left it in the last field.
		Title: fields[20],
	}
}

// parseWindowAfter parses the fields of a window's line, still in the output's bytes,
// keeping the strings of was, the window in the last snapshot, where they're the same.
func parseWindowAfter(fields [][]byte, was *Window) Window {
	return Window{
		ID:              was.ID,
		Index:           atoiBytes(fields[3]),
		Active:          string(fields[4]) == "1",
		Activity:        unixTime(int64(atoiBytes(fields[5]))),
		Command:         reuse(programName(fields[6]), was.Command),
		Name:            reuse(programName(fields[7]), was.Name),
		Path:            reuse(fields[8], was.Path),
		PaneID:          reuse(fields[9], was.PaneID),
		AlternateScreen: string(fields[10]) == "1",
		MouseReporting:  string(fields[11]) == "1",
		InMode:          string(fields[12]) == "1",
		Scroll: ScrollState{
			History: atoiBytes(fields[13]), Height: atoiBytes(fields[14]), Position: atoiBytes(fields[15]),
		},
		Panes:     atoiBytes(fields[16]),
		Width:     atoiBytes(fields[17]),
		Bell:      string(fields[18]) == "1",
		Attention: reuse(fields[19], was.Attention),
		Title:     reuse(fields[20], was.Title),
	}
}

// monitorFlagBytes reports whether a client's flags, as tmux's client_flags gives them, are
// a control client's which takes no output: one which only watches the server, as this
// program's own control clients do, or those of another copy of it. It isn't showing a
// session to anyone, so it isn't counted among the session's clients.
func monitorFlagBytes(flags []byte) bool {
	return bytes.Contains(flags, []byte("control-mode")) && bytes.Contains(flags, []byte("no-output"))
}

// windowFields is how many fields a window's line has. The last, its title, may itself
// contain the separator.
const windowFields = 21

// splitFields splits a line of the snapshot at the separator into dst, which it returns.
// Once dst is full, the rest of the line, separators and all, is its last field.
func splitFields(line string, dst []string) []string {
	for len(dst) < cap(dst)-1 {
		field, rest, found := strings.Cut(line, fieldSep)
		if !found {
			break
		}
		dst = append(dst, field)
		line = rest
	}
	return append(dst, line)
}

// splitFieldBytes is splitFields, for a line still in the output's bytes.
func splitFieldBytes(line []byte, dst [][]byte) [][]byte {
	for len(dst) < cap(dst)-1 {
		field, rest, found := bytes.Cut(line, separator)
		if !found {
			break
		}
		dst = append(dst, field)
		line = rest
	}
	return append(dst, line)
}

// atoiBytes parses a decimal number, returning 0 for anything else: tmux prints nothing
// for unset numbers.
func atoiBytes(b []byte) int {
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0') //nolint:mnd // decimal
	}
	return n
}

// NewSession creates a detached session and returns its ID. An empty name lets tmux pick
// one. An empty dir starts it in the server's default directory.
func (c *Client) NewSession(ctx context.Context, name string, dir string) (string, error) {
	args := []string{"new-session", "-d", "-P", "-F", "#{session_id}"}
	if name != "" {
		args = append(args, "-s", name)
	}
	if dir != "" {
		args = append(args, "-c", c.ServerPath(ctx, dir))
	}
	out, err := c.run(ctx, c.withDefaultShell(ctx, args)...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// KillSession destroys a session.
func (c *Client) KillSession(ctx context.Context, session string) error {
	_, err := c.run(ctx, "kill-session", "-t", session)
	return err
}

// RenameSession renames a session.
func (c *Client) RenameSession(ctx context.Context, session string, name string) error {
	_, err := c.run(ctx, "rename-session", "-t", session, "--", name)
	if err != nil && strings.Contains(err.Error(), "no current client") {
		// tmux before 3.0, as on RHEL 8, renames the session and then fails to redraw a
		// client's status line when none is attached.
		return nil
	}
	return err
}

// AttentionOption is the user option a program sets to ask for attention, on its
// window, its pane or its session, with what it wants as the value:
//
//	tmux set-option -w -t "$TMUX_PANE" @ttt-attention "Claude is waiting for your input"
const AttentionOption = "@ttt-attention"

// ClearAttention takes back a session's requests for attention: AttentionOption on the
// session, on each of its windows, and on each window's active pane, where the window
// had one. tmux before 3.0 has no pane options, and fails the pane's command, so those
// come last.
func (c *Client) ClearAttention(ctx context.Context, s *Session) error {
	args := []string{"set-option", "-q", "-u", "-t", s.ID, AttentionOption}
	// tmux before 3.0 has no pane options, and would refuse the whole command over one.
	v, _ := c.ServerVersion(ctx)
	paneOptions := HasPaneOptions(v)
	panes := []string{}
	for i := range s.Windows {
		w := &s.Windows[i]
		if w.Attention == "" {
			continue
		}
		args = append(args, ";", "set-option", "-q", "-w", "-u", "-t", w.ID, AttentionOption)
		if w.PaneID != "" && paneOptions {
			panes = append(panes, ";", "set-option", "-q", "-p", "-u", "-t", w.PaneID, AttentionOption)
		}
	}
	_, err := c.run(ctx, append(args, panes...)...)
	return err
}

// SwitchClient makes the client on tty show session.
func (c *Client) SwitchClient(ctx context.Context, tty string, session string) error {
	_, err := c.run(ctx, "switch-client", "-c", tty, "-t", session)
	return err
}

// ShowBuffer returns the contents of a paste buffer.
func (c *Client) ShowBuffer(ctx context.Context, name string) (string, error) {
	return c.run(ctx, "show-buffer", "-b", name)
}

// DeleteBuffer deletes a paste buffer.
func (c *Client) DeleteBuffer(ctx context.Context, name string) error {
	_, err := c.run(ctx, "delete-buffer", "-b", name)
	return err
}

// NewWindow creates a window at the end of a session, makes it the session's current
// window and returns its ID. An empty dir starts it in the session's directory.
func (c *Client) NewWindow(ctx context.Context, session string, dir string) (string, error) {
	// "session:" would be the lowest free index, which may be between windows: the new
	// one goes after the last.
	ids, err := c.run(ctx, "list-windows", "-t", session, "-F", "#{window_id}")
	if err != nil {
		return "", err
	}
	args := []string{"new-window", "-t", session + ":", "-P", "-F", "#{window_id}"}
	if fields := strings.Fields(ids); len(fields) > 0 {
		args = []string{"new-window", "-a", "-t", fields[len(fields)-1], "-P", "-F", "#{window_id}"}
	}
	if dir != "" {
		args = append(args, "-c", c.ServerPath(ctx, dir))
	}
	out, err := c.run(ctx, c.withDefaultShell(ctx, args)...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// RenameWindow renames a window, given by its ID. tmux stops renaming it automatically
// after the program running in it.
func (c *Client) RenameWindow(ctx context.Context, window string, name string) error {
	_, err := c.run(ctx, "rename-window", "-t", window, "--", name)
	if err != nil && strings.Contains(err.Error(), "no current client") {
		// As for RenameSession: tmux before 3.0 renames it, then fails to redraw a
		// client's status line when none is attached.
		return nil
	}
	return err
}

// SelectWindow makes a window, given by its ID such as @3, its session's current
// window. Every client showing the session follows it.
func (c *Client) SelectWindow(ctx context.Context, window string) error {
	_, err := c.run(ctx, "select-window", "-t", window)
	return err
}

// ScrollState is where a pane's view is in its history.
type ScrollState struct {
	// History is the number of lines scrolled off the top of the pane.
	History int
	// Height is the pane's height in lines.
	Height int
	// Position is how many lines up from the bottom the view is: 0 unless in copy mode.
	Position int
}

// atoi parses a decimal number, returning 0 if it's invalid.
func atoi(s string) int {
	if s == "" {
		// tmux prints nothing for unset numbers, such as scroll_position outside copy
		// mode: don't make an error to throw away.
		return 0
	}
	n, _ := strconv.Atoi(s)
	return n
}

// parseScroll parses the scroll formats. tmux prints an empty scroll_position outside copy
// mode.
func parseScroll(history, height, position string) ScrollState {
	var st ScrollState
	st.History, st.Height, st.Position = atoi(history), atoi(height), atoi(position)
	return st
}

// scrollStateFormat prints a ScrollState.
//
//nolint:gochecknoglobals
var scrollStateFormat = strings.Join([]string{"#{history_size}", "#{pane_height}", "#{scroll_position}"}, fieldSep)

// ScrollPane scrolls a pane's history by lines: up for negative, down for positive. It
// returns where the view ended up. Scrolling up enters copy mode, which leaves again on
// scrolling back to the bottom, as tmux's own mouse wheel binding does.
func (c *Client) ScrollPane(ctx context.Context, pane string, lines int) (ScrollState, error) {
	args := []string{}
	switch {
	case lines < 0:
		args = append(args, "copy-mode", "-e", "-t", pane, ";",
			"send-keys", "-X", "-N", strconv.Itoa(-lines), "-t", pane, "scroll-up", ";")
	case lines > 0:
		args = append(args, "send-keys", "-X", "-N", strconv.Itoa(lines), "-t", pane, "scroll-down", ";")
	}
	args = append(args, "display-message", "-p", "-t", pane, scrollStateFormat)
	out, err := c.run(ctx, args...)
	if err != nil {
		return ScrollState{}, err
	}
	fields := strings.Split(strings.TrimSpace(out), fieldSep)
	if len(fields) != 3 { //nolint:mnd // the fields of scrollStateFormat
		return ScrollState{}, errors.Errorf("unexpected scroll state %q", out)
	}
	return parseScroll(fields[0], fields[1], fields[2]), nil
}

// ErrCaptureCrashes is returned instead of capturing a pane on a tmux server whose
// capture-pane corrupts its heap and aborts, taking every session with it.
var ErrCaptureCrashes = errors.New("this tmux crashes when capturing a pane, which would end every " +
	"session on the server: upgrade tmux to save scrollback")

// CaptureCrashes reports whether a tmux version, as ServerVersion returns it, crashes in
// capture-pane. RHEL 10 ships a pre-release git snapshot of tmux, which reports itself as
// next-3.4, that does.
func CaptureCrashes(version string) bool {
	return strings.HasPrefix(strings.TrimSpace(version), "next-3.4")
}

// versionCommand asks the server's version, and its process ID.
//
//nolint:gochecknoglobals // a fixed command
var versionCommand = [][]string{{"display-message", "-p", "#{version}|#{pid}"}}

// ServerVersion returns the version of the tmux server, as #{version} reports it. It's
// asked again at most once a minute.
func (c *Client) ServerVersion(ctx context.Context) (string, error) {
	c.mu.Lock()
	version, at := c.version, c.versionAt
	c.mu.Unlock()
	if version != "" && time.Since(at) < versionTTL {
		return version, nil
	}
	// A running control client can say, as the version is the server's, not a
	// session's, without starting tmux: on a long run, asking each minute adds up. It's
	// never started for this, as starting one asks the version.
	var out string
	err := errControlClosed
	if cc := c.runningControl(); cc != nil {
		out, err = cc.run(ctx, versionCommand, c.Timeout, nil)
	}
	if err != nil {
		out, err = c.run(ctx, versionCommand[0]...)
	}
	version, pid, _ := strings.Cut(strings.TrimSpace(out), "|")
	if err == nil && version != "" {
		c.mu.Lock()
		c.version, c.versionAt = version, time.Now()
		c.mu.Unlock()
		c.checkServerExe(ctx, version, pid)
	}
	return version, err
}

// checkServerExe chooses the tmux to run against a server older than 3.6: the server's
// own executable, through /proc, where the host has one and it's that server's tmux.
// Clients of tmux 3.6 and later can't attach to servers of 3.5 and before, nor clients
// before 3.6 to later servers, though other commands work: so once a newer tmux is
// installed, as the resumable build is, a server started before keeps working, and
// /proc keeps the executable it runs even once it's replaced.
func (c *Client) checkServerExe(ctx context.Context, version, pid string) {
	if !before36(version) || pid == "" || strings.Trim(pid, "0123456789") != "" {
		c.serverExe.Store(nil)
		return
	}
	exe := "/proc/" + pid + "/exe"
	if cur := c.serverExe.Load(); cur != nil && *cur == exe {
		return
	}
	// It's the server's tmux if it says it's that version: the process could be another
	// by now, and some hosts have no /proc, or don't let it be read. Older tmux names
	// itself by how it was run, so it says "exe 2.7".
	c.serverExe.Store(&exe)
	out, err := c.runDirect(ctx, nil, "-V")
	if f := strings.Fields(out); err != nil || len(f) != 2 || f[1] != version {
		c.serverExe.Store(nil)
	}
}

// before36 reports whether a tmux version is before 3.6.
func before36(version string) bool {
	var major, minor int
	v := strings.TrimPrefix(strings.TrimSpace(version), "next-")
	if _, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil {
		return false
	}
	return major < 3 || (major == 3 && minor < 6) //nolint:mnd // tmux 3.6
}

// CaptureHistory returns all the history and visible text of a session's current pane,
// with lines tmux wrapped joined again and trailing blanks removed. tmux before 3.0 pads
// joined lines with spaces to the pane width. On a tmux whose capture-pane crashes, it
// returns ErrCaptureCrashes without trying.
func (c *Client) CaptureHistory(ctx context.Context, session string) (string, error) {
	version, err := c.ServerVersion(ctx)
	if err != nil {
		return "", err
	}
	if CaptureCrashes(version) {
		return "", errors.Wrap(ErrCaptureCrashes, "tmux "+version)
	}
	out, err := c.run(ctx, "capture-pane", "-p", "-J", "-S", "-", "-E", "-", "-t", session)
	if err != nil {
		return "", err
	}
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Join(lines, "\n"), nil
}

// HasSession reports whether a session exists.
func (c *Client) HasSession(ctx context.Context, session string) (bool, error) {
	_, err := c.run(ctx, "has-session", "-t", session)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrNoSession), isNoServerError(err.Error()):
		return false, nil
	default:
		return false, err
	}
}
