package claudehooks

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const theirs = `{
  "model": "opus",
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "audit.sh"}]}
    ],
    "Notification": [
      {"hooks": [{"type": "command", "command": "notify-send Claude"}]}
    ]
  },
  "env": {"A": "1"}
}`

func TestAddRemove(t *testing.T) {
	s := Settings{Dir: true, Exists: true, Data: []byte(theirs)}
	st, err := Check(s)
	if err != nil || st.Installed || st.Others != 2 {
		t.Fatalf("before: %+v, %v", st, err)
	}
	added, err := Add(s)
	if err != nil {
		t.Fatal(err)
	}
	st, err = Check(Settings{Exists: true, Data: added})
	if err != nil || !st.Installed || st.Others != 2 {
		t.Fatalf("after adding: %+v, %v\n%s", st, err, added)
	}
	// The file's own settings stay, in their order.
	text := string(added)
	last := -1
	for _, want := range []string{`"model"`, `"hooks"`, "audit.sh", "notify-send", "ttt-agent", `"env"`} {
		at := strings.Index(text, want)
		if at < last {
			t.Errorf("order not kept: %s too early\n%s", want, text)
		}
		last = at
	}
	// Adding again changes nothing.
	again, err := Add(Settings{Exists: true, Data: added})
	if err != nil || string(again) != string(added) {
		t.Errorf("adding twice changed the file:\n%s", again)
	}
	removed, err := Remove(Settings{Exists: true, Data: added})
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	_ = json.Unmarshal(removed, &got)
	_ = json.Unmarshal([]byte(theirs), &want)
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("removing didn't give the file back:\n%s", removed)
	}
}

func TestAddToNothing(t *testing.T) {
	for _, s := range []Settings{{}, {Dir: true, Exists: true, Data: []byte("  \n")}, {Exists: true, Data: []byte(`{"hooks": null}`)}} {
		added, err := Add(s)
		if err != nil {
			t.Fatal(err)
		}
		if st, _ := Check(Settings{Exists: true, Data: added}); !st.Installed || st.Others != 0 {
			t.Errorf("%q: %+v\n%s", s.Data, st, added)
		}
		removed, _ := Remove(Settings{Exists: true, Data: added})
		if strings.TrimSpace(string(removed)) != "{}" {
			t.Errorf("%q: removed: %s", s.Data, removed)
		}
	}
}

func TestOursSharingAGroup(t *testing.T) {
	data := `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"log.sh"},` +
		`{"type":"command","command":"\"$HOME/.cache/tmux-tabbed-terminal/agent/ttt-agent\" attention --clear"}]}]}}`
	st, err := Check(Settings{Exists: true, Data: []byte(data)})
	if err != nil || st.Installed || !st.Outdated || st.Others != 1 {
		t.Fatalf("half installed: %+v, %v", st, err)
	}
	removed, err := Remove(Settings{Exists: true, Data: []byte(data)})
	if err != nil || !strings.Contains(string(removed), "log.sh") || strings.Contains(string(removed), "ttt-agent") {
		t.Errorf("removed: %s, %v", removed, err)
	}
}

// TestContextCommand runs the SessionStart hook's command in a shell: it tells Claude
// about the clipboard in tmux, apostrophes and all, and nothing outside it.
func TestContextCommand(t *testing.T) {
	run := func(env ...string) string {
		cmd := exec.Command("sh", "-c", contextCommand) //nolint:gosec // test
		cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if got := run("TMUX=/tmp/tmux-1000/default,1,0"); got != clipboardContext+"\n" {
		t.Errorf("in tmux:\n%s", got)
	}
	if got := run(); got != "" {
		t.Errorf("outside tmux: %q", got)
	}
	if !strings.Contains(clipboardContext, "user's") {
		t.Error("the test should cover an apostrophe")
	}
	if st, _ := Check(Settings{Exists: true, Data: []byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":` +
		string(must(json.Marshal(contextCommand))) + `}]}]}}`)}); st.Others != 0 || !st.Outdated {
		t.Errorf("not known as ours: %+v", st)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestInvalid(t *testing.T) {
	for _, data := range []string{`[1]`, `{"a":`, `{"hooks": 3}`, `{"hooks": {"Stop": {}}}`, `{} {}`} {
		if _, err := Add(Settings{Exists: true, Data: []byte(data)}); err == nil {
			t.Errorf("%s: no error", data)
		}
	}
}

// TestScripts runs the read and write scripts here, as on a host, with a home of their
// own.
func TestScripts(t *testing.T) {
	home := t.TempDir()
	run := func(ctx context.Context, stdin io.Reader, stdout io.Writer, argv ...string) error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // test
		cmd.Env = append(os.Environ(), "HOME="+home)
		cmd.Stdin, cmd.Stdout = stdin, stdout
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return &scriptError{err, stderr.String()}
		}
		return nil
	}
	ctx := context.Background()
	s, err := Read(ctx, run)
	if err != nil || s.Dir || s.Exists {
		t.Fatalf("no ~/.claude: %+v, %v", s, err)
	}
	data, _ := Add(s)
	if err := Write(ctx, run, s, data); err != nil {
		t.Fatal(err)
	}
	s, err = Read(ctx, run)
	if err != nil || !s.Exists || string(s.Data) != string(data) {
		t.Fatalf("after writing: %+v, %v", s, err)
	}
	if fi, _ := os.Stat(filepath.Join(home, ".claude", "settings.json")); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// Changed since it was read: not written.
	path := filepath.Join(home, ".claude", "settings.json")
	if err := os.WriteFile(path, []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(ctx, run, s, []byte("{}\n")); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("wrote over a changed file: %v", err)
	}
	// Written through a link, with a backup.
	target := filepath.Join(home, "dotfiles-settings.json")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	s, _ = Read(ctx, run)
	data, _ = Add(s)
	if err := Write(ctx, run, s, data); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(path); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
	if got, _ := os.ReadFile(target); string(got) != string(data) {
		t.Error("not written through the link")
	}
	if got, _ := os.ReadFile(path + ".ttt-backup"); string(got) != theirs {
		t.Errorf("backup: %s", got)
	}
}

type scriptError struct {
	err    error
	stderr string
}

func (e *scriptError) Error() string { return e.err.Error() + ": " + e.stderr }

// TestHookCommands runs the hooks' commands in a shell, with and without the attention
// command, and checks what they ran.
func TestHookCommands(t *testing.T) {
	cache := t.TempDir()
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	// tmux and the attention command just say how they were run.
	fake := "#!/bin/sh\necho \"$(basename \"$0\") $*\" >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(fake), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	run := func(command string) string {
		t.Helper()
		_ = os.Remove(log)
		cmd := exec.Command("sh", "-c", command)
		cmd.Env = append(os.Environ(), "XDG_CACHE_HOME="+cache, "TMUX_PANE=%7", "PATH="+bin+":"+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		got, _ := os.ReadFile(log)
		return strings.TrimSpace(string(got))
	}
	if got := run(askCommand); got != "tmux set-option -w -t %7 @ttt-attention Claude needs your attention" {
		t.Errorf("without the agent, asking: %q", got)
	}
	if got := run(clearCommand); got != "tmux set-option -wu -t %7 @ttt-attention" {
		t.Errorf("without the agent, clearing: %q", got)
	}
	agent := filepath.Join(cache, marker)
	if err := os.MkdirAll(filepath.Dir(agent), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, []byte(fake), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	if got := run(askCommand); got != "ttt-agent attention" {
		t.Errorf("with the agent, asking: %q", got)
	}
	if got := run(clearCommand); got != "ttt-agent attention --clear" {
		t.Errorf("with the agent, clearing: %q", got)
	}
}

// TestEnsureCommand installs the attention command here, as on a host without it, from a
// stand-in agent, and then leaves it alone.
func TestEnsureCommand(t *testing.T) {
	cache := t.TempDir()
	run := func(ctx context.Context, stdin io.Reader, stdout io.Writer, argv ...string) error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // test
		cmd.Env = append(os.Environ(), "XDG_CACHE_HOME="+cache)
		cmd.Stdin, cmd.Stdout = stdin, stdout
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return &scriptError{err, stderr.String()}
		}
		return nil
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte("#!/bin/sh\necho v-test\n"))
	_ = zw.Close()
	asked := ""
	agent := func(system, machine string) ([]byte, error) {
		asked = system + " " + machine
		return buf.Bytes(), nil
	}
	ctx := context.Background()
	installed, err := EnsureCommand(ctx, run, agent)
	if err != nil || !installed || asked == "" {
		t.Fatalf("installing: %v, %v, asked for %q", installed, err, asked)
	}
	out, err := exec.Command(filepath.Join(cache, marker), "version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "v-test" {
		t.Fatalf("installed command: %q, %v", out, err)
	}
	if installed, err := EnsureCommand(ctx, run, agent); err != nil || installed {
		t.Errorf("again: %v, %v", installed, err)
	}
	// An agent that doesn't run isn't put in place.
	_ = os.Remove(filepath.Join(cache, marker))
	buf.Reset()
	zw = gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte("#!/bin/sh\nexit 1\n"))
	_ = zw.Close()
	if _, err := EnsureCommand(ctx, run, agent); err == nil {
		t.Error("installed an agent that doesn't run")
	}
	if _, err := os.Stat(filepath.Join(cache, marker)); err == nil {
		t.Error("a broken agent was put in place")
	}
}
