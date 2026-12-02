package attention

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want request
		ok   bool
	}{
		{nil, request{}, true},
		{[]string{"Build", "finished"}, request{reason: "Build finished"}, true},
		{[]string{"--clear"}, request{clear: true}, true},
		{[]string{"--", "-x", "failed"}, request{reason: "-x failed"}, true},
		{[]string{"--clear", "why"}, request{clear: true, reason: "why"}, false},
		{[]string{"--bogus"}, request{}, false},
	} {
		got, ok := parseArgs(tc.args)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("%q: got %+v, %v; want %+v, %v", tc.args, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFromHook(t *testing.T) {
	notification := `{"hook_event_name":"Notification","message":"Claude needs your permission to use Bash","title":"Claude Code","notification_type":"permission_prompt"}`
	for _, tc := range []struct {
		name  string
		req   request
		input string
		want  request
	}{
		{"notification", request{}, notification, request{reason: "Claude needs your permission to use Bash"}},
		{"title only", request{}, `{"hook_event_name":"Notification","title":"Claude Code"}`, request{reason: "Claude Code"}},
		{"prompt", request{}, `{"hook_event_name":"UserPromptSubmit","prompt":"go on"}`, request{clear: true}},
		{"auth", request{}, `{"hook_event_name":"Notification","message":"Signed in","notification_type":"auth_success"}`, request{skip: true}},
		{"other event", request{}, `{"hook_event_name":"Stop"}`, request{}},
		{"not json", request{}, "hello", request{}},
		{"empty", request{}, "", request{}},
	} {
		if got := fromHook(tc.req, []byte(tc.input)); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestCleanReason(t *testing.T) {
	if got := cleanReason("  Claude needs\n your\tpermission "); got != "Claude needs your permission" {
		t.Errorf("got %q", got)
	}
	if got := cleanReason(""); got != DefaultReason {
		t.Errorf("empty: got %q", got)
	}
	long := cleanReason(strings.Repeat("é", 300))
	if n := len([]rune(long)); n != maxReason || !strings.HasSuffix(long, "…") {
		t.Errorf("long: %d runes, %q", n, long[len(long)-8:])
	}
}

// TestMain runs the command as a Claude Code hook would, in a pane of a real tmux server,
// and checks the window's option.
func TestMainAsHook(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	// A socket's path has to be short.
	dir, err := os.MkdirTemp("", "ttt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	c := tmux.NewClient()
	c.SocketPath = filepath.Join(dir, "s")
	tmuxOut := func(args ...string) string {
		t.Helper()
		argv := c.Argv(args...)
		out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput() //nolint:gosec // test
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	pane := tmuxOut("new-session", "-d", "-P", "-F", "#{pane_id}")
	t.Cleanup(func() {
		argv := c.Argv("kill-server")
		_ = exec.Command(argv[0], argv[1:]...).Run() //nolint:gosec // test
	})
	option := func() string {
		t.Helper()
		return tmuxOut("display-message", "-p", "-t", pane, "#{"+tmux.AttentionOption+"}")
	}
	run := func(input string, args ...string) {
		t.Helper()
		in := filepath.Join(dir, "in")
		if err := os.WriteFile(in, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(in)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var stderr bytes.Buffer
		if code := Main(context.Background(), "ttt-agent", args, f, &stderr); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, stderr.String())
		}
	}

	// Outside tmux, nothing is done.
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	run(`{"hook_event_name":"Notification","message":"x"}`)

	t.Setenv("TMUX", c.SocketPath+",1,0")
	t.Setenv("TMUX_PANE", pane)
	run(`{"hook_event_name":"Notification","message":"Claude needs your permission to use Bash"}`)
	if got := option(); got != "Claude needs your permission to use Bash" {
		t.Fatalf("after a notification: %q", got)
	}
	run(`{"hook_event_name":"UserPromptSubmit","prompt":"yes"}`)
	if got := option(); got != "" {
		t.Fatalf("after a prompt: %q", got)
	}
	run("", "Build", "finished")
	if got := option(); got != "Build finished" {
		t.Fatalf("with a reason: %q", got)
	}
	run(`{"hook_event_name":"Notification","message":"ignored: --clear wins"}`, "--clear")
	if got := option(); got != "" {
		t.Fatalf("after --clear: %q", got)
	}
}
