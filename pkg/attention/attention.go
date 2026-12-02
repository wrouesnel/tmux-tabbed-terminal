// Package attention lets a program running in tmux ask tmux-tabbed-terminal for the
// user's attention, or take the request back, by setting or clearing the @ttt-attention
// option of its window. It's meant above all as a Claude Code hook: given the hook's JSON
// on its standard input, a Notification asks with Claude's message and a UserPromptSubmit
// takes the request back.
//
// Both ttt-agent and the application run it as their attention command, so the same hook
// works on every host:
//
//	ttt-agent attention [--clear] [reason]
package attention

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// Command is the argument which runs this command.
const Command = "attention"

// DefaultReason is what a request says when nothing says why.
const DefaultReason = "Needs attention"

// maxReason is the longest reason kept, in runes: the list shows one line of it.
const maxReason = 200

// maxInput is the most of a hook's input read.
const maxInput = 1 << 20

// Claude Code's hook events this command acts on.
const (
	eventNotification     = "Notification"
	eventUserPromptSubmit = "UserPromptSubmit"
)

// hookInput is what of a Claude Code hook's input is used.
type hookInput struct {
	Event   string `json:"hook_event_name"`
	Message string `json:"message"`
	Title   string `json:"title"`
	Type    string `json:"notification_type"`
}

// quietNotifications are Claude Code notifications which don't ask for anything.
var quietNotifications = map[string]bool{"auth_success": true}

// request is what the command is asked to do: set the reason, or clear it.
type request struct {
	clear  bool
	reason string
	// skip is set for a hook's input that asks for nothing.
	skip bool
}

const usage = `usage: %[1]s attention [--clear] [reason]

Asks tmux-tabbed-terminal for attention to the tmux window this runs in, with a reason,
or with --clear takes the request back. Outside tmux it does nothing.

As a Claude Code hook it reads the hook's input: a Notification asks with Claude's
message, and a UserPromptSubmit takes the request back.
`

// Main runs the command with its arguments, after the word attention, and returns its
// exit status. stdin is read, for a hook's input, only when neither --clear nor a reason
// is given and it isn't a terminal: a script's own input is left alone.
func Main(ctx context.Context, program string, args []string, stdin *os.File, stderr io.Writer) int {
	req, ok := parseArgs(args)
	if !ok {
		fmt.Fprintf(stderr, usage, program)
		return 2 //nolint:mnd // usage
	}
	pane := os.Getenv("TMUX_PANE")
	if pane == "" || os.Getenv("TMUX") == "" {
		// Not in tmux: there's nothing to ask.
		return 0
	}
	if !req.clear && req.reason == "" && stdin != nil && !isTerminal(stdin) {
		data, _ := io.ReadAll(io.LimitReader(stdin, maxInput))
		req = fromHook(req, data)
	}
	if req.skip {
		return 0
	}
	if err := apply(ctx, pane, req); err != nil {
		fmt.Fprintf(stderr, "%s attention: %v\n", program, err)
		return 1
	}
	return 0
}

// parseArgs reads the command's arguments: --clear, and a reason.
func parseArgs(args []string) (request, bool) {
	req := request{}
	words := []string{}
	flags := true
	for _, a := range args {
		switch {
		case flags && (a == "--clear" || a == "-c"):
			req.clear = true
		case flags && a == "--":
			flags = false
		case flags && strings.HasPrefix(a, "-"):
			return req, false
		default:
			flags = false
			words = append(words, a)
		}
	}
	req.reason = strings.Join(words, " ")
	return req, !req.clear || req.reason == ""
}

// fromHook applies a Claude Code hook's input, if that's what data is, to a request.
func fromHook(req request, data []byte) request {
	var in hookInput
	if len(strings.TrimSpace(string(data))) == 0 || json.Unmarshal(data, &in) != nil {
		return req
	}
	switch in.Event {
	case eventUserPromptSubmit:
		return request{clear: true}
	case eventNotification:
		if req.clear {
			return req
		}
		if quietNotifications[in.Type] {
			return request{skip: true}
		}
		if req.reason == "" {
			req.reason = in.Message
		}
		if req.reason == "" {
			req.reason = in.Title
		}
	}
	return req
}

// cleanReason makes a reason one line, no longer than the list shows.
func cleanReason(reason string) string {
	reason = strings.Join(strings.Fields(strings.ToValidUTF8(reason, "")), " ")
	if utf8.RuneCountInString(reason) > maxReason {
		reason = string([]rune(reason)[:maxReason-1]) + "…"
	}
	if reason == "" {
		return DefaultReason
	}
	return reason
}

// apply sets or clears the option of the pane's window, in the tmux server the pane is in.
func apply(ctx context.Context, pane string, req request) error {
	args := []string{"set-option", "-q", "-w", "-t", pane, tmux.AttentionOption, cleanReason(req.reason)}
	if req.clear {
		args = []string{"set-option", "-q", "-w", "-u", "-t", pane, tmux.AttentionOption}
	}
	out, err := exec.CommandContext(ctx, "tmux", args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// isTerminal reports whether f is a terminal rather than a pipe or file.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// HookPath is the attention command's path on every host, in the form a hook's shell
// expands: the agent in use on a remote host, or the application on its own.
const HookPath = `${XDG_CACHE_HOME:-$HOME/.cache}/tmux-tabbed-terminal/agent/ttt-agent`

// LocalPath is HookPath on this host, or "" when there's no home directory.
func LocalPath() string {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		cache = filepath.Join(home, ".cache")
	}
	return filepath.Join(cache, "tmux-tabbed-terminal", "agent", "ttt-agent")
}

// LinkLocal puts the application at HookPath on this host, unless something that runs is
// there already, as an agent another host's application installed is: both serve as the
// attention command.
func LinkLocal() error {
	path := LocalPath()
	if path == "" || runtime.GOOS == "windows" {
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.Symlink(self, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
