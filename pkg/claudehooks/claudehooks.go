// Package claudehooks adds Claude Code's hooks for tmux-tabbed-terminal to a host's
// ~/.claude/settings.json, and takes them out again: a Notification hook which asks for
// attention with Claude's message, and a UserPromptSubmit hook which takes the request
// back, which both run the host's attention command (see package attention); and a
// SessionStart hook which tells Claude, in a tmux session, how to put text and files on
// the user's desktop clipboard, through the tmux paste buffers the application copies
// there.
//
// The rest of the file is kept as it was: its other settings and hooks, in their order.
package claudehooks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"

	"github.com/pkg/errors"
)

// Hook events and the notifications which ask for attention.
const (
	eventNotification     = "Notification"
	eventUserPromptSubmit = "UserPromptSubmit"
	eventSessionStart     = "SessionStart"
	notificationMatcher   = "permission_prompt|elicitation_dialog|idle_prompt"
)

// marker is in the command of every hook of ours, and no one else's.
const marker = "tmux-tabbed-terminal/agent/ttt-agent"

// The hooks' commands run the attention command where it is, and where it isn't, as on a
// host reached through another, which has no agent of its own, set the option directly.
const (
	askCommand = `a="${XDG_CACHE_HOME:-$HOME/.cache}/` + marker + `"; ` +
		`if [ -x "$a" ]; then exec "$a" attention; ` +
		`elif [ -n "$TMUX_PANE" ]; then tmux set-option -w -t "$TMUX_PANE" @ttt-attention 'Claude needs your attention'; fi`
	clearCommand = `a="${XDG_CACHE_HOME:-$HOME/.cache}/` + marker + `"; ` +
		`if [ -x "$a" ]; then exec "$a" attention --clear; ` +
		`elif [ -n "$TMUX_PANE" ]; then tmux set-option -wu -t "$TMUX_PANE" @ttt-attention; fi`
)

// ClipboardFileBuffer starts the name of a tmux paste buffer that asks the application to
// put a file on the desktop clipboard: the buffer holds the file's absolute path.
const ClipboardFileBuffer = "ttt-file-"

// clipboardContext is what Claude is told at the start of a session in tmux.
const clipboardContext = `This terminal is shown in tmux-tabbed-terminal (ttt), which puts each new tmux ` +
	`paste buffer on the user's desktop clipboard. To copy text to the user's clipboard, as when asked to ` +
	`put something on their clipboard, pipe it to: tmux load-buffer -` + "\n" +
	`To copy a file there, such as an image to paste as a picture, run: ` +
	`tmux set-buffer -b "` + ClipboardFileBuffer + `$(date +%s)-$$" "$(realpath FILE)"` + "\n" +
	`ttt copies an image as the picture and any other text file as its text.`

// contextCommand prints clipboardContext in a tmux session. The variable names where the
// attention command is, as the other hooks do, so it's known as one of ours.
var contextCommand = `a="${XDG_CACHE_HOME:-$HOME/.cache}/` + marker + `"; ` +
	`[ -n "$TMUX" ] && printf '%s\n' '` + strings.ReplaceAll(clipboardContext, "'", `'\''`) + `'; exit 0`

// hook and group are a hook and a group of them under an event, as the file has them.
type hook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

type group struct {
	Matcher string `json:"matcher,omitempty"`
	Hooks   []hook `json:"hooks"`
}

// ours are the groups added, by event.
func ours() []struct {
	event string
	group group
} {
	return []struct {
		event string
		group group
	}{
		{eventNotification, group{Matcher: notificationMatcher, Hooks: []hook{{"command", askCommand}}}},
		{eventUserPromptSubmit, group{Hooks: []hook{{"command", clearCommand}}}},
		{eventSessionStart, group{Hooks: []hook{{"command", contextCommand}}}},
	}
}

// Settings is a host's ~/.claude/settings.json as read.
type Settings struct {
	// Dir is set when ~/.claude exists, as it does once Claude Code has run.
	Dir bool
	// Exists is set when the file does, and Data is then what it holds.
	Exists bool
	Data   []byte
}

// sum names the file's content as read, so a write can check nothing changed it since.
func (s Settings) sum() string {
	if !s.Exists {
		return "none"
	}
	h := sha256.Sum256(s.Data)
	return hex.EncodeToString(h[:])
}

// Status is what the hooks of a settings file are.
type Status struct {
	// Installed is set when every hook of ours is there, and Outdated when only some are,
	// as an earlier version added.
	Installed bool
	Outdated  bool
	// Others is how many hooks of the file's own there are.
	Others int
}

// Check reads the hooks of a settings file.
func Check(s Settings) (Status, error) {
	root, err := parseObject(s.Data)
	if err != nil {
		return Status{}, err
	}
	hooks, err := hooksOf(root)
	if err != nil {
		return Status{}, err
	}
	st := Status{Installed: true}
	found := map[string]bool{}
	for _, m := range hooks {
		groups, err := groupsOf(m.value)
		if err != nil {
			return Status{}, errors.Wrapf(err, "hooks.%s", m.key)
		}
		for _, g := range groups {
			for _, h := range g.Hooks {
				if isOurs(h) {
					found[m.key] = true
				} else {
					st.Others++
				}
			}
		}
	}
	for _, o := range ours() {
		st.Installed = st.Installed && found[o.event]
	}
	st.Outdated = !st.Installed && len(found) > 0
	return st, nil
}

// Add returns the settings file with our hooks in it, once each.
func Add(s Settings) ([]byte, error) {
	return edit(s, true)
}

// Remove returns the settings file without our hooks.
func Remove(s Settings) ([]byte, error) {
	return edit(s, false)
}

// Preview is what Add adds, as JSON, for showing.
func Preview() string {
	var b strings.Builder
	for i, o := range ours() {
		data, _ := json.MarshalIndent([]group{o.group}, "", "  ")
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString(`"` + o.event + `": ` + string(data))
	}
	return b.String()
}

// edit takes our hooks out of a settings file, and puts them back at the end of their
// events if add is set.
func edit(s Settings, add bool) ([]byte, error) {
	root, err := parseObject(s.Data)
	if err != nil {
		return nil, err
	}
	hooks, err := hooksOf(root)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(hooks); i++ {
		raw, err := withoutOurs(hooks[i].value)
		if err != nil {
			return nil, errors.Wrapf(err, "hooks.%s", hooks[i].key)
		}
		if raw == nil {
			hooks = append(hooks[:i], hooks[i+1:]...)
			i--
			continue
		}
		hooks[i].value = raw
	}
	if add {
		for _, o := range ours() {
			g, _ := json.Marshal(o.group)
			value, ok := hooks.get(o.event)
			if !ok {
				value = json.RawMessage("[]")
			}
			value = appendRaw(value, g)
			hooks.set(o.event, value)
		}
	}
	if len(hooks) == 0 {
		root.remove("hooks")
	} else {
		root.set("hooks", hooks.marshal())
	}
	var out bytes.Buffer
	if err := json.Indent(&out, root.marshal(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// isOurs reports whether a hook is one of ours.
func isOurs(h hook) bool {
	return strings.Contains(h.Command, marker)
}

// hooksOf returns a settings file's hooks object, empty if it has none.
func hooksOf(root object) (object, error) {
	raw, ok := root.get("hooks")
	if !ok || string(raw) == "null" {
		return object{}, nil
	}
	hooks, err := parseObject(raw)
	return hooks, errors.Wrap(err, "hooks")
}

// groupsOf reads an event's groups of hooks.
func groupsOf(raw json.RawMessage) ([]group, error) {
	var groups []group
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, errors.New("isn't a list of hook groups")
	}
	return groups, nil
}

// withoutOurs returns an event's groups without our hooks, leaving everything else of
// them as it was, or nil if no group is left.
func withoutOurs(raw json.RawMessage) (json.RawMessage, error) {
	var groups []json.RawMessage
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, errors.New("isn't a list of hook groups")
	}
	kept := []json.RawMessage{}
	changed := false
	for _, g := range groups {
		obj, err := parseObject(g)
		if err != nil {
			return nil, err
		}
		hooksRaw, ok := obj.get("hooks")
		if !ok {
			kept = append(kept, g)
			continue
		}
		var hooks []json.RawMessage
		if err := json.Unmarshal(hooksRaw, &hooks); err != nil {
			return nil, errors.New("a group's hooks aren't a list")
		}
		left := []json.RawMessage{}
		for _, h := range hooks {
			var parsed hook
			if json.Unmarshal(h, &parsed) == nil && isOurs(parsed) {
				changed = true
				continue
			}
			left = append(left, h)
		}
		switch {
		case len(left) == len(hooks):
			kept = append(kept, g)
		case len(left) > 0:
			data, _ := json.Marshal(left)
			obj.set("hooks", data)
			kept = append(kept, obj.marshal())
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}
	if !changed {
		return raw, nil
	}
	data, _ := json.Marshal(kept)
	return data, nil
}

// appendRaw appends an element to a JSON list.
func appendRaw(list json.RawMessage, elem []byte) json.RawMessage {
	var elems []json.RawMessage
	_ = json.Unmarshal(list, &elems)
	data, _ := json.Marshal(append(elems, elem))
	return data
}

// member and object are a JSON object's members, in order.
type member struct {
	key   string
	value json.RawMessage
}

type object []member

// parseObject reads a JSON object, keeping its members' order. Empty input is an empty
// object.
func parseObject(data []byte) (object, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return object{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("isn't a JSON object")
	}
	o := object{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, errors.Wrap(err, "isn't valid JSON")
		}
		key, _ := t.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errors.Wrap(err, "isn't valid JSON")
		}
		o = append(o, member{key, value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, errors.Wrap(err, "isn't valid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("has more after its JSON object")
	}
	return o, nil
}

func (o object) get(key string) (json.RawMessage, bool) {
	for _, m := range o {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

func (o *object) set(key string, value json.RawMessage) {
	for i := range *o {
		if (*o)[i].key == key {
			(*o)[i].value = value
			return
		}
	}
	*o = append(*o, member{key, value})
}

func (o *object) remove(key string) {
	for i := range *o {
		if (*o)[i].key == key {
			*o = append((*o)[:i], (*o)[i+1:]...)
			return
		}
	}
}

// marshal writes the object compactly, its values as they were.
func (o object) marshal() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// Runner runs a command on a host, with stdin, if it isn't nil, as its input, writing its
// output to stdout.
type Runner func(ctx context.Context, stdin io.Reader, stdout io.Writer, argv ...string) error

// readScript says whether ~/.claude and its settings.json exist, on a line of its own,
// and then writes the file.
const readScript = `d="$HOME/.claude"; f="$d/settings.json"
if [ ! -d "$d" ]; then echo nodir; exit 0; fi
if [ ! -f "$f" ]; then echo nofile; exit 0; fi
echo file
exec cat -- "$f"`

// writeScript writes its input to ~/.claude/settings.json, if the file is still as it
// was read, its checksum the first argument ("none" for no file), keeping the old file
// as settings.json.ttt-backup. A file that's a link, as one kept with dotfiles may be,
// is written through.
const writeScript = `umask 077
d="$HOME/.claude"; f="$d/settings.json"
mkdir -p "$d" || exit 1
sum() { (sha256sum "$1" 2>/dev/null || shasum -a 256 "$1") | cut -d ' ' -f 1; }
if [ -f "$f" ]; then
	[ "$(sum "$f")" = "$1" ] || { echo "settings.json changed since it was read" >&2; exit 3; }
	cp -- "$f" "$f.ttt-backup" || exit 1
elif [ "$1" != none ]; then
	echo "settings.json changed since it was read" >&2; exit 3
fi
if [ -L "$f" ]; then exec cat > "$f"; fi
t=$(mktemp "$d/.settings.json.XXXXXX") || exit 1
trap 'rm -f -- "$t"' EXIT
cat > "$t" || exit 1
mv -f -- "$t" "$f" || exit 1
trap - EXIT`

// Read reads a host's ~/.claude/settings.json.
func Read(ctx context.Context, run Runner) (Settings, error) {
	var out bytes.Buffer
	if err := run(ctx, nil, &out, "sh", "-c", readScript); err != nil {
		return Settings{}, errors.Wrap(err, "reading ~/.claude/settings.json")
	}
	state, data, _ := bytes.Cut(out.Bytes(), []byte("\n"))
	switch string(state) {
	case "nodir":
		return Settings{}, nil
	case "nofile":
		return Settings{Dir: true}, nil
	case "file":
		return Settings{Dir: true, Exists: true, Data: data}, nil
	}
	return Settings{}, errors.Errorf("reading ~/.claude/settings.json: unexpected %q", state)
}

// Write writes a host's ~/.claude/settings.json, read as was, as data, unless it changed
// since it was read.
func Write(ctx context.Context, run Runner, was Settings, data []byte) error {
	err := run(ctx, bytes.NewReader(data), io.Discard, "sh", "-c", writeScript, "sh", was.sum())
	return errors.Wrap(err, "writing ~/.claude/settings.json")
}

// commandScript says whether the host has the attention command, and if not, what
// platform it is.
const commandScript = `a="${XDG_CACHE_HOME:-$HOME/.cache}/` + marker + `"
if [ -x "$a" ]; then echo ok; else echo missing "$(uname -s)" "$(uname -m)"; fi`

// installCommandScript puts the gzipped agent its input gives where hooks run it as the
// attention command, once it's checked it runs. An agent the application starts later
// puts its own there in its place.
const installCommandScript = `umask 077
d="${XDG_CACHE_HOME:-$HOME/.cache}/tmux-tabbed-terminal/agent"
mkdir -p "$d" || exit 1
t=$(mktemp "$d/.ttt-agent.XXXXXX") || exit 1
trap 'rm -f -- "$t"' EXIT
gzip -dc > "$t" || exit 1
chmod 700 "$t" || exit 1
"$t" version > /dev/null || { echo "the agent doesn't run here" >&2; exit 1; }
mv -f -- "$t" "$d/ttt-agent" || exit 1
trap - EXIT`

// EnsureCommand puts the attention command on a host which doesn't have it, as one the
// application reaches without its agent doesn't, so the hooks run it rather than set the
// option themselves, without Claude's message. agent returns the gzipped agent for a
// platform, as uname -s and uname -m name it. It reports whether it installed it.
func EnsureCommand(ctx context.Context, run Runner, agent func(system, machine string) ([]byte, error)) (bool, error) {
	var out bytes.Buffer
	if err := run(ctx, nil, &out, "sh", "-c", commandScript); err != nil {
		return false, errors.Wrap(err, "looking for the attention command")
	}
	fields := strings.Fields(out.String())
	if len(fields) == 1 && fields[0] == "ok" {
		return false, nil
	}
	if len(fields) != 3 || fields[0] != "missing" { //nolint:mnd // the word and the platform
		return false, errors.Errorf("looking for the attention command: unexpected %q", out.String())
	}
	gz, err := agent(fields[1], fields[2])
	if err != nil {
		return false, err
	}
	if err := run(ctx, bytes.NewReader(gz), io.Discard, "sh", "-c", installCommandScript); err != nil {
		return false, errors.Wrap(err, "installing the attention command")
	}
	return true, nil
}
