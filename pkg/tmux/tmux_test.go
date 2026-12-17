package tmux_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// newTestClient returns a client for a private tmux server which is killed when the test
// ends. The test is skipped if tmux isn't installed.
func newTestClient(t *testing.T) *tmux.Client {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	c := tmux.NewClient()
	c.SocketName = fmt.Sprintf("ttt-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		argv := c.Argv("kill-server")
		_ = exec.Command(argv[0], argv[1:]...).Run() //nolint:gosec // test helper
		// tmux leaves its socket behind when its server ends.
		dir := os.Getenv("TMUX_TMPDIR")
		if dir == "" {
			dir = "/tmp"
		}
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), c.SocketName))
	})
	t.Cleanup(c.Close)
	return c
}

func TestSnapshotWithoutServer(t *testing.T) {
	c := newTestClient(t)
	snap, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Sessions) != 0 {
		t.Fatalf("got %d sessions, want 0", len(snap.Sessions))
	}
}

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)

	id, err := c.NewSession(ctx, "alpha", t.TempDir())
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if id == "" || id[0] != '$' {
		t.Fatalf("session ID %q doesn't look like a tmux session ID", id)
	}
	if _, err := c.NewSession(ctx, "", ""); err != nil {
		t.Fatalf("NewSession without name: %v", err)
	}

	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Sessions) != 2 {
		t.Fatalf("got %d sessions, want 2", len(snap.Sessions))
	}
	alpha := snap.Session(id)
	if alpha == nil {
		t.Fatalf("session %s missing from snapshot", id)
	}
	if alpha.Name != "alpha" {
		t.Errorf("name: got %q, want alpha", alpha.Name)
	}
	if len(alpha.Windows) != 1 || alpha.ActiveWindow() == nil {
		t.Errorf("windows: got %+v, want one active window", alpha.Windows)
	}
	if alpha.Activity().IsZero() {
		t.Error("session has no activity time")
	}

	if err := c.RenameSession(ctx, id, "beta gamma"); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}
	snap, _ = c.Snapshot(ctx)
	if got := snap.Session(id).Name; got != "beta gamma" {
		t.Errorf("renamed: got %q, want %q", got, "beta gamma")
	}

	// Scrolling up enters copy mode; scrolling back down to the bottom leaves it.

	argv := c.Argv("send-keys", "-t", id, "seq 1 200", "Enter")
	if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil { //nolint:gosec // test
		t.Fatalf("send-keys: %v: %s", err, out)
	}
	// Wait for the shell to print enough to scroll.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if snap, _ = c.Snapshot(ctx); snap.Session(id).ActiveWindow().Scroll.History > 20 {
			break
		}
	}
	pane := snap.Session(id).ActiveWindow().PaneID
	st, err := c.ScrollPane(ctx, pane, -10)
	if err != nil {
		t.Fatalf("ScrollPane up: %v", err)
	}
	if st.Position != 10 || st.History == 0 || st.Height == 0 {
		t.Fatalf("scroll state after scrolling up: %+v", st)
	}
	snap, _ = c.Snapshot(ctx)
	if !snap.Session(id).ActiveWindow().InMode {
		t.Fatal("scrolling up didn't enter copy mode")
	}
	if st, err = c.ScrollPane(ctx, pane, 20); err != nil || st.Position != 0 {
		t.Fatalf("ScrollPane down: %+v, %v", st, err)
	}
	snap, _ = c.Snapshot(ctx)
	if snap.Session(id).ActiveWindow().InMode {
		t.Fatal("scrolling to the bottom didn't leave copy mode")
	}

	history, err := c.CaptureHistory(ctx, id)
	switch {
	case errors.Is(err, tmux.ErrCaptureCrashes):
		t.Logf("not capturing on this tmux: %v", err)
	case err != nil:
		t.Fatalf("CaptureHistory: %v", err)
	case !strings.Contains(history, "\n1\n2\n3\n") || !strings.Contains(history, "\n200\n"):
		t.Errorf("history doesn't hold the output: %q", history)
	}

	if ok, err := c.HasSession(ctx, id); err != nil || !ok {
		t.Fatalf("HasSession before kill: %v, %v", ok, err)
	}
	if err := c.KillSession(ctx, id); err != nil {
		t.Fatalf("KillSession: %v", err)
	}
	if ok, err := c.HasSession(ctx, id); err != nil || ok {
		t.Fatalf("HasSession after kill: %v, %v", ok, err)
	}
}

func TestSelectWindow(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)

	id, err := c.NewSession(ctx, "windows", t.TempDir())
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	argv := c.Argv("new-window", "-t", id)
	if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil { //nolint:gosec // test
		t.Fatalf("new-window: %v: %s", err, out)
	}

	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	ws := snap.Session(id).Windows
	if len(ws) != 2 || ws[0].Active || !ws[1].Active {
		t.Fatalf("windows: got %+v, want two with the second active", ws)
	}

	if err := c.SelectWindow(ctx, ws[0].ID); err != nil {
		t.Fatalf("SelectWindow: %v", err)
	}
	snap, _ = c.Snapshot(ctx)
	if got := snap.Session(id).ActiveWindow(); got == nil || got.ID != ws[0].ID {
		t.Fatalf("active window: got %+v, want %s", got, ws[0].ID)
	}
}

// TestAttention sets a request for attention as a program would, on a window, a pane or
// a session, and clears it.
func TestAttention(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)
	tmuxRun := func(args ...string) {
		t.Helper()
		argv := c.Argv(args...)
		if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil { //nolint:gosec // test
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	id, err := c.NewSession(ctx, "agent", t.TempDir())
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	tmuxRun("new-window", "-d", "-t", id)
	attention := func() (*tmux.Session, string) {
		t.Helper()
		snap, err := c.Snapshot(ctx)
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		return snap.Session(id), snap.Session(id).Attention()
	}
	if _, got := attention(); got != "" {
		t.Fatalf("attention before any request: %q", got)
	}
	// Set on the second window, which isn't the current one, through a pane in it.
	s, _ := attention()
	second := s.Windows[1]
	tmuxRun("set-option", "-w", "-t", second.PaneID, tmux.AttentionOption, "Claude needs your permission")
	s, got := attention()
	if got != "Claude needs your permission" || s.Windows[0].Attention != "" {
		t.Fatalf("window request: got %q, windows %+v", got, s.Windows)
	}
	if err := c.ClearAttention(ctx, s); err != nil {
		t.Fatalf("ClearAttention: %v", err)
	}
	if _, got := attention(); got != "" {
		t.Fatalf("window request after clearing: %q", got)
	}

	// On the session: every window has it, and clearing takes it from the session.
	tmuxRun("set-option", "-t", id, tmux.AttentionOption, "waiting")
	s, got = attention()
	if got != "waiting" {
		t.Fatalf("session request: got %q", got)
	}
	if err := c.ClearAttention(ctx, s); err != nil {
		t.Fatalf("ClearAttention: %v", err)
	}
	if _, got := attention(); got != "" {
		t.Fatalf("session request after clearing: %q", got)
	}

	// On the current window's pane, where tmux has pane options.
	if v, _ := c.ServerVersion(ctx); strings.HasPrefix(v, "2.") {
		return
	}
	s, _ = attention()
	tmuxRun("set-option", "-p", "-t", s.ActiveWindow().PaneID, tmux.AttentionOption, "pane")
	s, got = attention()
	if got != "pane" {
		t.Fatalf("pane request: got %q", got)
	}
	if err := c.ClearAttention(ctx, s); err != nil {
		t.Fatalf("ClearAttention: %v", err)
	}
	if _, got := attention(); got != "" {
		t.Fatalf("pane request after clearing: %q", got)
	}
}

func TestNewAndRenameWindow(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)

	id, err := c.NewSession(ctx, "windows", t.TempDir())
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	dir := t.TempDir()
	win, err := c.NewWindow(ctx, id, dir)
	// tmux reports the directory as it takes it: on Windows, a Cygwin tmux's POSIX path.
	dir = c.ServerPath(ctx, dir)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	if win == "" || win[0] != '@' {
		t.Fatalf("window ID %q doesn't look like a tmux window ID", win)
	}

	if err := c.RenameWindow(ctx, win, "logs -- tail"); err != nil {
		t.Fatalf("RenameWindow: %v", err)
	}
	// The shell may take a moment to report its directory.
	var snap *tmux.Snapshot
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if snap, _ = c.Snapshot(ctx); snap.Session(id).ActiveWindow().Path == dir {
			break
		}
	}
	ws := snap.Session(id).Windows
	if len(ws) != 2 || ws[1].ID != win {
		t.Fatalf("windows: got %+v, want the new window %s last", ws, win)
	}
	if !ws[1].Active {
		t.Error("the new window isn't the session's current window")
	}
	if ws[1].Name != "logs -- tail" {
		t.Errorf("name: got %q, want %q", ws[1].Name, "logs -- tail")
	}
	if ws[1].Path != dir {
		t.Errorf("directory: got %q, want %q", ws[1].Path, dir)
	}
}

func TestParseSnapshot(t *testing.T) {
	out := strings.ReplaceAll("S\t$1\tmain\t100\t2\n"+
		"S\t$2\tother\t200\t0\n"+
		"W\t$1\t@2\t1\t1\t150\tvim\teditor\t/src\t%5\t1\t0\t1\t500\t40\t12\t2\t120\t0\t\ttitle\twith sep\n"+
		// Windows of different sessions may come in any order.
		"W\t$2\t@3\t0\t1\t0\tbash\tsecond\t/\t%6\t0\t0\t0\t0\t40\t\t1\t80\t1\tClaude is waiting\t\n"+
		"W\t$1\t@1\t0\t0\t300\tbash\tshell\t/home\t%4\t0\t0\t0\t0\t40\t\t1\t80\t0\t\t\n"+
		"W\t$9\t@9\t0\t1\t1\tbash\torphan\t/\t%9\t0\t0\t0\t0\t40\t\t1\t80\t0\t\t\n"+
		"C\t/dev/pts/4\t$1\tattached,focused,UTF-8\n"+
		// Control clients which take no output only watch: they're left out.
		"C\t\t$1\tattached,control-mode,ignore-size,no-output,UTF-8\n"+
		"B\tbuffer2\t400\t11\n"+
		"B\tbuffer1\t350\t5\n"+
		"garbage\n", "\t", "^|^")
	snap := tmux.ParseSnapshot(out)
	if len(snap.Sessions) != 2 {
		t.Fatalf("got %d sessions, want 2", len(snap.Sessions))
	}
	main := snap.Session("$1")
	if len(main.Windows) != 2 || main.Windows[0].ID != "@1" {
		t.Fatalf("windows not sorted by index: %+v", main.Windows)
	}
	if got := main.ActiveWindow().Command; got != "vim" {
		t.Errorf("active window command: got %q, want vim", got)
	}
	if got := main.ActiveWindow().Path; got != "/src" {
		t.Errorf("path: got %q, want /src", got)
	}
	if got := main.ActiveWindow().Scroll; got != (tmux.ScrollState{History: 500, Height: 40, Position: 12}) {
		t.Errorf("scroll: got %+v", got)
	}
	if aw := main.ActiveWindow(); aw.PaneID != "%5" || !aw.AlternateScreen || aw.MouseReporting || !aw.InMode {
		t.Errorf("pane fields: got %+v", aw)
	}
	if aw := main.ActiveWindow(); aw.Panes != 2 || aw.Width != 120 {
		t.Errorf("panes and width: got %d, %d", aw.Panes, aw.Width)
	}
	if aw := main.ActiveWindow(); aw.Bell || aw.Attention != "" || main.Bell() || main.Attention() != "" {
		t.Errorf("bell and attention: got %v, %q", aw.Bell, aw.Attention)
	}
	if o := snap.Session("$2"); !o.Bell() || o.Attention() != "Claude is waiting" {
		t.Errorf("other session's bell and attention: got %v, %q", o.Bell(), o.Attention())
	}
	if got := main.ActiveWindow().Title; got != "title^|^with sep" {
		t.Errorf("title: got %q", got)
	}
	if got := main.Activity().Unix(); got != 300 {
		t.Errorf("activity: got %d, want 300", got)
	}
	if len(snap.Clients) != 1 || main.Attached != 1 {
		t.Errorf("clients: got %+v, %d attached; want the watching control client left out", snap.Clients, main.Attached)
	}
	if got := snap.ClientSession("/dev/pts/4"); got != "$1" {
		t.Errorf("client session: got %q, want $1", got)
	}
	if ws := snap.Session("$2").Windows; len(ws) != 1 || ws[0].ID != "@3" {
		t.Errorf("other session's windows: got %+v, want @3", ws)
	}
	if snap.Session("$2").Activity() != (time.Time{}) {
		t.Error("session without window activity should have no activity")
	}
	if b := snap.Buffer; b == nil || b.Name != "buffer2" || b.Created.Unix() != 400 || b.Size != 11 {
		t.Errorf("newest buffer: got %+v, want buffer2", b)
	}
}

func TestParseSnapshotSharesUnchangedWindows(t *testing.T) {
	lines := func(s ...string) string {
		return strings.ReplaceAll(strings.Join(s, "\n")+"\n", "\t", "^|^")
	}
	const (
		s1  = "S\t$1\tmain\t100\t0"
		s2  = "S\t$2\tbusy\t200\t0"
		w1a = "W\t$1\t@1\t0\t1\t300\tbash\tshell\t/\t%1\t0\t0\t0\t10\t40\t\t1\t80\t0\t\t"
		w1b = "W\t$1\t@2\t1\t0\t300\tvim\tedit\t/\t%2\t0\t0\t0\t10\t40\t\t1\t80\t0\t\t"
		w2  = "W\t$2\t@3\t0\t1\t400\tmake\tbuild\t/\t%%3\t0\t0\t0\t%d\t40\t\t1\t80\t0\t\t"
	)
	first := tmux.ParseSnapshotAfter(lines(s1, s2, w1a, w1b, fmt.Sprintf(w2, 10)), nil)
	// The busy session's history grew; the other's windows are as they were.
	second := tmux.ParseSnapshotAfter(lines(s1, s2, w1a, w1b, fmt.Sprintf(w2, 11)), first)

	if first.Session("$1") != second.Session("$1") {
		t.Error("unchanged session wasn't shared")
	}
	now := second.Session("$1").Windows
	if second.Session("$2") == first.Session("$2") {
		t.Error("changed session was shared")
	}
	busy := second.Session("$2").Windows
	if len(busy) != 1 || busy[0].Scroll.History != 11 || &busy[0] == &first.Session("$2").Windows[0] {
		t.Errorf("changed session's windows: got %+v, want new ones with history 11", busy)
	}
	if first.Session("$2").Windows[0].Scroll.History != 10 {
		t.Error("the last snapshot changed")
	}
	// Parsed afresh, the same output gives the same snapshot.
	if fresh := tmux.ParseSnapshot(lines(s1, s2, w1a, w1b, fmt.Sprintf(w2, 11))); !reflect.DeepEqual(
		fresh.Session("$1").Windows, now) || !reflect.DeepEqual(fresh.Session("$2").Windows, busy) {
		t.Errorf("shared windows differ from parsing afresh: %+v", fresh)
	}
}

// snapshotOutput makes the snapshot command's output for n sessions of two windows each,
// the first's history being history, with a client and a buffer.
func snapshotOutput(n, history int, extra ...string) []byte {
	return busySnapshotOutput(n, 1, history, extra...)
}

// busySnapshotOutput is snapshotOutput with the first busy sessions' history at history.
func busySnapshotOutput(n, busy, history int, extra ...string) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "S\t$%d\ts%d\t100\t1\n", i, i)
	}
	for i := range n {
		h := 5
		if i < busy {
			h = history
		}
		fmt.Fprintf(&b, "W\t$%d\t@%d\t0\t1\t300\tbash\tshell\t/\t%%%d\t0\t0\t0\t%d\t40\t\t1\t80\t0\t\t\n", i, 2*i, 2*i, h)
		fmt.Fprintf(&b, "W\t$%d\t@%d\t1\t0\t300\tvim\tedit\t/\t%%%d\t0\t0\t0\t5\t40\t\t1\t80\t0\t\ttitle\n", i, 2*i+1, 2*i+1)
	}
	b.WriteString("C\t/dev/pts/1\t$0\tattached\n")
	for _, e := range extra {
		b.WriteString(e + "\n")
	}
	b.WriteString("B\tbuffer0\t400\t11\n")
	return []byte(strings.ReplaceAll(b.String(), "\t", "^|^"))
}

func TestParseSnapshotSharesUnchanged(t *testing.T) {
	first := tmux.ParseSnapshotBytes(snapshotOutput(3, 10), nil)
	second := tmux.ParseSnapshotBytes(snapshotOutput(3, 11), first)
	if second.Session("$0") == first.Session("$0") || second.Session("$0").Windows[0].Scroll.History != 11 {
		t.Errorf("changed session: got %+v", second.Session("$0"))
	}
	for _, id := range []string{"$1", "$2"} {
		if second.Session(id) != first.Session(id) {
			t.Errorf("session %s wasn't shared", id)
		}
	}
	if second.Buffer != first.Buffer || second.Clients[0].TTY != "/dev/pts/1" {
		t.Errorf("buffer or clients: %+v, %+v", second.Buffer, second.Clients)
	}
	// A watching control client on $1 changes its count of clients, if not its line.
	third := tmux.ParseSnapshotBytes(snapshotOutput(3, 11, "C\t\t$1\tcontrol-mode,no-output"), second)
	if s := third.Session("$1"); s == second.Session("$1") || s.Attached != 0 {
		t.Errorf("session with a watching client: got %+v, want 0 attached", s)
	}
	if fourth := tmux.ParseSnapshotBytes(snapshotOutput(3, 11), third); fourth.Session("$1").Attached != 1 {
		t.Errorf("session after the watching client left: got %+v, want 1 attached", fourth.Session("$1"))
	}
}

// TestParseSnapshotAllocations checks that what a poll allocates when one session changed
// doesn't grow with the number of sessions, beyond the list of them.
func TestParseSnapshotAllocations(t *testing.T) {
	allocs := func(n, busy int) float64 {
		a, b := busySnapshotOutput(n, busy, 10), busySnapshotOutput(n, busy, 11)
		prev := tmux.ParseSnapshotBytes(a, nil)
		return testing.AllocsPerRun(50, func() {
			prev = tmux.ParseSnapshotBytes(b, prev)
			a, b = b, a
		})
	}
	// What a poll makes doesn't grow with the sessions, nor with how many changed. The
	// usual numbers make the snapshot with its list of sessions, and the changed sessions
	// with their windows: two objects, and here a third for the sessions' places, which
	// the client keeps between polls. More are made apart: four.
	few, usual, many := allocs(5, 1), allocs(30, 2), allocs(100, 20)
	if few > 3 || usual > 3 || many > 4 {
		t.Errorf("allocations: %v with 5 sessions, one changed; %v with 30, 2 changed; %v with 100, 20 changed",
			few, usual, many)
	}
}

func TestParseSnapshotKeepsStrings(t *testing.T) {
	first := tmux.ParseSnapshotBytes(snapshotOutput(3, 10), nil)
	second := tmux.ParseSnapshotBytes(snapshotOutput(3, 11), first)
	was, is := first.Session("$0"), second.Session("$0")
	if was == is || is.Windows[0].Scroll.History != 11 {
		t.Fatalf("changed session: got %+v", is)
	}
	same := func(a, b string) bool { return unsafe.StringData(a) == unsafe.StringData(b) }
	for i := range is.Windows {
		w, old := is.Windows[i], was.Windows[i]
		if !same(w.ID, old.ID) || !same(w.Name, old.Name) || !same(w.Command, old.Command) ||
			!same(w.Path, old.Path) || !same(w.PaneID, old.PaneID) || !same(w.Title, old.Title) {
			t.Errorf("window %s's strings weren't kept", w.ID)
		}
	}
	if !same(is.ID, was.ID) || !same(is.Name, was.Name) {
		t.Error("the session's strings weren't kept")
	}
	if &second.Clients[0] != &first.Clients[0] {
		t.Error("the clients weren't shared")
	}

	// A renamed window and session get the new names.
	renamed := strings.ReplaceAll(string(snapshotOutput(3, 12)), "^|^edit^|^", "^|^notes^|^")
	renamed = strings.Replace(renamed, "^|^s0^|^", "^|^main^|^", 1)
	third := tmux.ParseSnapshotBytes([]byte(renamed), second)
	if s := third.Session("$0"); s.Name != "main" || s.Windows[1].Name != "notes" || s.Windows[0].Name != "shell" {
		t.Errorf("renamed: got %q, windows %+v", s.Name, s.Windows)
	}
}

func TestBufferNewerThan(t *testing.T) {
	at := func(name string, secs int64) *tmux.Buffer {
		return &tmux.Buffer{Name: name, Created: time.Unix(secs, 0)}
	}
	old := at("buffer1", 100)
	for _, tc := range []struct {
		name string
		b    *tmux.Buffer
		want bool
	}{
		{"later", at("buffer2", 101), true},
		{"same second, another name", at("buffer2", 100), true},
		{"the same buffer", at("buffer1", 100), false},
		// The newest buffer was deleted, leaving an older one first.
		{"earlier", at("buffer0", 99), false},
		{"no creation times, another name", &tmux.Buffer{Name: "buffer2"}, true},
	} {
		prev := old
		if tc.b.Created.IsZero() {
			prev = &tmux.Buffer{Name: "buffer1"}
		}
		if got := tc.b.NewerThan(prev); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if !old.NewerThan(nil) {
		t.Error("a buffer isn't newer than none")
	}
}

func TestBuffers(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)
	if _, err := c.NewSession(ctx, "buffers", t.TempDir()); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Buffer != nil {
		t.Fatalf("new server has a buffer: %+v", snap.Buffer)
	}

	text := "first line\nsecond ünïcode line\n"
	for _, s := range []string{"older", text} {
		argv := c.Argv("set-buffer", "--", s)
		if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil { //nolint:gosec // test
			t.Fatalf("set-buffer: %v: %s", err, out)
		}
	}
	snap, err = c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Buffer == nil || snap.Buffer.Size != len(text) {
		t.Fatalf("newest buffer: got %+v, want one of %d bytes", snap.Buffer, len(text))
	}
	got, err := c.ShowBuffer(ctx, snap.Buffer.Name)
	if err != nil {
		t.Fatalf("ShowBuffer: %v", err)
	}
	if got != text {
		t.Errorf("contents: got %q, want %q", got, text)
	}
}

func TestEnviron(t *testing.T) {
	got := tmux.Environ([]string{"HOME=/h", "TMUX=/tmp/x,1,0", "TMUX_PANE=%1", "TMUXP=keep"})
	want := []string{"HOME=/h", "TMUXP=keep"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"":              "''",
		"list-sessions": "list-sessions",
		"$1":            "'$1'",
		";":             "';'",
		"#{session_id}": "'#{session_id}'",
		"it's":          `'it'\''s'`,
		"a\tb":          "'a\tb'",
	}
	for in, want := range cases {
		if got := tmux.ShellQuote(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

// TestRemoteThroughSSH runs a session lifecycle through the ssh code path, with a fake ssh
// that runs the remote command through a local shell. That checks the remote command
// survives the remote shell's parsing.
func TestRemoteThroughSSH(t *testing.T) {
	ctx := context.Background()
	local := newTestClient(t)
	fake, err := filepath.Abs("testdata/fake-ssh")
	if err != nil {
		t.Fatal(err)
	}
	remote := &tmux.Client{
		Binary:     "tmux",
		SocketName: local.SocketName,
		SSH:        &tmux.SSH{Destination: "test-host", Binary: fake, ControlDir: t.TempDir()},
	}
	if !remote.Remote() {
		t.Fatal("client with SSH is not remote")
	}

	snap, err := remote.Snapshot(ctx)
	if err != nil || len(snap.Sessions) != 0 {
		t.Fatalf("Snapshot before start: %+v, %v", snap, err)
	}
	id, err := remote.NewSession(ctx, "it's remote", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	snap, err = remote.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if s := snap.Session(id); s == nil || s.Name != "it's remote" || len(s.Windows) != 1 {
		t.Fatalf("session through ssh: %+v", snap)
	}

	// A buffer copied on the remote host reads back through ssh unchanged.
	text := "it's \"$HOME\" `here`\nand a second line\n"
	argv := local.Argv("set-buffer", "--", text)
	if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil { //nolint:gosec // test
		t.Fatalf("set-buffer: %v: %s", err, out)
	}
	if snap, err = remote.Snapshot(ctx); err != nil || snap.Buffer == nil {
		t.Fatalf("buffer through ssh: %+v, %v", snap, err)
	}
	if got, err := remote.ShowBuffer(ctx, snap.Buffer.Name); err != nil || got != text {
		t.Fatalf("ShowBuffer through ssh: %q, %v; want %q", got, err, text)
	}

	if err := remote.KillSession(ctx, id); err != nil {
		t.Fatalf("KillSession: %v", err)
	}

	// Servers before tmux 3.6 are attached to with their own tmux, through /proc.
	argv = remote.AttachArgv("$7")
	tmuxCmd, _, _ := strings.Cut(argv[len(argv)-1], " ")
	if tmuxCmd != "tmux" && !strings.HasPrefix(tmuxCmd, "/proc/") {
		t.Fatalf("attach argv: %q", argv)
	}
	if argv[0] != fake || argv[1] != "-t" || argv[len(argv)-1] != tmuxCmd+" -u -L "+local.SocketName+" attach-session -t '$7'" {
		t.Fatalf("attach argv: %q", argv)
	}
}

// TestCopyFileThroughSSH copies files with awkward names and contents through the fake
// ssh, and refuses directories.
func TestCopyFileThroughSSH(t *testing.T) {
	fake, err := filepath.Abs("testdata/fake-ssh")
	if err != nil {
		t.Fatal(err)
	}
	ssh := &tmux.SSH{Destination: "test-host", Binary: fake, ControlDir: t.TempDir()}
	dir := t.TempDir()
	content := []byte("binary\x00\xff and text\n")
	name := filepath.Join(dir, "it's a $file `x`.bin")
	if err := os.WriteFile(name, content, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ssh.CopyFile(context.Background(), &out, name); err != nil {
		t.Fatalf("CopyFile: %v", err)
	}
	if !bytes.Equal(out.Bytes(), content) {
		t.Errorf("copied %q, want %q", out.Bytes(), content)
	}
	// ~/ is the home directory, wherever ssh starts.
	t.Setenv("HOME", dir)
	out.Reset()
	if err := ssh.CopyFile(context.Background(), &out, "~/"+filepath.Base(name)); err != nil {
		t.Fatalf("CopyFile in the home directory: %v", err)
	}
	if !bytes.Equal(out.Bytes(), content) {
		t.Errorf("copied %q from the home directory", out.Bytes())
	}
	err = ssh.CopyFile(context.Background(), &out, dir)
	if err == nil || !strings.Contains(err.Error(), "isn't a file") {
		t.Errorf("copying a directory: %v", err)
	}
}

// TestUploadThroughSSH uploads files with awkward names through the fake ssh, which never
// replace a file already there, and leave nothing behind when they fail.
func TestUploadThroughSSH(t *testing.T) {
	fake, err := filepath.Abs("testdata/fake-ssh")
	if err != nil {
		t.Fatal(err)
	}
	ssh := &tmux.SSH{Destination: "test-host", Binary: fake, ControlDir: t.TempDir()}
	ctx := context.Background()
	dir := t.TempDir()
	content := []byte("binary\x00\xff and text\n")
	cases := []struct{ name, want string }{
		{"it's a $file `x`.tar.gz", "it's a $file `x`.tar.gz"},
		{"it's a $file `x`.tar.gz", "it's a $file `x`.tar-2.gz"},
		{"it's a $file `x`.tar.gz", "it's a $file `x`.tar-3.gz"},
		{"-n", "-n"},
		{".bashrc", ".bashrc"},
		{".bashrc", ".bashrc-2"},
		{"README", "README"},
		{"README", "README-2"},
	}
	for _, c := range cases {
		saved, err := ssh.Upload(ctx, bytes.NewReader(content), dir, c.name)
		if err != nil || saved != filepath.Join(dir, c.want) {
			t.Fatalf("Upload %q: %q, %v; want %q", c.name, saved, err, c.want)
		}
		if got, _ := os.ReadFile(saved); !bytes.Equal(got, content) {
			t.Errorf("uploaded %q to %s", got, saved)
		}
	}
	// ~/ is the home directory, wherever ssh starts.
	t.Setenv("HOME", dir)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if saved, err := ssh.Upload(ctx, strings.NewReader("x"), "~/sub", "a.txt"); err != nil ||
		saved != filepath.Join(dir, "sub", "a.txt") {
		t.Errorf("Upload to the home directory: %q, %v", saved, err)
	}
	if _, err := ssh.Upload(ctx, strings.NewReader("x"), filepath.Join(dir, "missing"), "a.txt"); err == nil {
		t.Error("uploaded to a missing directory")
	}
	if _, err := ssh.Upload(ctx, strings.NewReader("x"), dir, "a/b"); err == nil {
		t.Error("uploaded to a name with a slash")
	}
	// The uploads and sub: no hidden part files left behind.
	if entries, _ := os.ReadDir(dir); len(entries) != len(cases)+1 {
		t.Errorf("%d files in the directory, want %d", len(entries), len(cases)+1)
	}
}

// TestCopyFileSized checks a copy reports the file's size before its contents, and that
// the size line, however it's split across writes, isn't part of the file.
func TestCopyFileSized(t *testing.T) {
	fake, err := filepath.Abs("testdata/fake-ssh")
	if err != nil {
		t.Fatal(err)
	}
	ssh := &tmux.SSH{Destination: "test-host", Binary: fake, ControlDir: t.TempDir()}
	dir := t.TempDir()
	for _, content := range [][]byte{[]byte("12345\n67890"), {}} {
		name := filepath.Join(dir, "f")
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		size := int64(-1)
		err := ssh.CopyFileSized(context.Background(), &out, name, func(n int64) {
			if out.Len() != 0 {
				t.Error("the size came after some of the file")
			}
			size = n
		})
		if err != nil || size != int64(len(content)) || !bytes.Equal(out.Bytes(), content) {
			t.Errorf("%q: size %d, copied %q, %v", content, size, out.Bytes(), err)
		}
	}

	// One byte at a time, as a slow connection might deliver it.
	var out bytes.Buffer
	size := int64(-1)
	sw := tmux.NewSizeWriter(&out, func(n int64) { size = n })
	for _, b := range []byte("   42\nabc") {
		if _, err := sw.Write([]byte{b}); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if size != 42 || out.String() != "abc" {
		t.Errorf("byte at a time: size %d, file %q", size, out.String())
	}
	if _, err := tmux.NewSizeWriter(&out, nil).Write([]byte("not a size\n")); err == nil {
		t.Error("a bad size line was taken")
	}
}

// TestRemoteThroughHops runs tmux through three nested ssh hops, each a fake ssh which
// runs its command through a shell, as each real hop's sshd would. The quoting has to
// survive a shell per hop.
func TestRemoteThroughHops(t *testing.T) {
	ctx := context.Background()
	local := newTestClient(t)
	fake, err := filepath.Abs("testdata/fake-ssh")
	if err != nil {
		t.Fatal(err)
	}
	first := &tmux.SSH{Destination: "bastion", Binary: fake, ControlDir: t.TempDir()}
	second := &tmux.SSH{Destination: "inner", Binary: fake, Via: first}
	third := &tmux.SSH{Destination: "db", Binary: fake, Via: second}
	if got := third.Name(); got != "db via inner via bastion" {
		t.Fatalf("Name: got %q", got)
	}
	remote := &tmux.Client{Binary: "tmux", SocketName: local.SocketName, SSH: third}

	id, err := remote.NewSession(ctx, "it's 3 hops; deep", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	snap, err := remote.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if s := snap.Session(id); s == nil || s.Name != "it's 3 hops; deep" {
		t.Fatalf("session through hops: %+v", snap)
	}
	out, err := third.Output(ctx, "echo", "a b", "$HOME")
	if err != nil || out != "a b $HOME\n" {
		t.Fatalf("Output: %q, %v", out, err)
	}

	argv := remote.AttachArgv(id)
	if argv[0] != fake || argv[1] != "-t" || !strings.Contains(argv[len(argv)-1], "-t") {
		t.Fatalf("attach through hops should be interactive at every hop: %q", argv)
	}
}

func TestAttachArgvFeatures(t *testing.T) {
	c := tmux.NewClient()
	c.SocketName = "s"
	if got, want := strings.Join(c.AttachArgv("$1"), " "), "tmux -u -L s attach-session -t $1"; got != want {
		t.Errorf("without features: %q, want %q", got, want)
	}
	got := strings.Join(c.AttachArgv("$1", "hyperlinks", "clipboard"), " ")
	if want := "tmux -u -L s -T hyperlinks,clipboard attach-session -t $1"; got != want {
		t.Errorf("with features: %q, want %q", got, want)
	}
}

func TestSupportsHyperlinks(t *testing.T) {
	for version, want := range map[string]bool{
		"3.4": true, "3.5a": true, "3.6\n": true, "4.0": true,
		"3.3a": false, "2.7": false, "next-3.4": false, "openbsd-7.5": false, "master": false, "": false,
	} {
		if got := tmux.SupportsHyperlinks(version); got != want {
			t.Errorf("SupportsHyperlinks(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestParseLayout(t *testing.T) {
	out := strings.ReplaceAll("P\t%0\t0\t0\t43\t28\t0\t/home/u\n"+
		"P\t%2\t44\t0\t43\t28\t1\t/srv/with\tsep\n"+
		"O\t2\ttop\n"+
		"garbage\n", "\t", "^|^")
	l := tmux.ParseLayout(out)
	if len(l.Panes) != 2 || l.Top != 2 {
		t.Fatalf("got %+v", l)
	}
	if p := l.Panes[1]; p.ID != "%2" || p.Left != 44 || p.Width != 43 || p.Height != 28 || !p.InMode || p.Path != "/srv/with^|^sep" {
		t.Errorf("second pane: %+v", p)
	}
	for _, c := range []struct {
		col, row      int
		want          string
		paneCol, pRow int
	}{
		{0, 2, "%0", 0, 0}, {42, 29, "%0", 42, 27}, {44, 5, "%2", 0, 3}, {86, 2, "%2", 42, 0},
		{43, 5, "", 0, 0}, {10, 1, "", 0, 0}, {10, 30, "", 0, 0},
	} {
		p, col, row := l.PaneAt(c.col, c.row)
		got := ""
		if p != nil {
			got = p.ID
		}
		if got != c.want || col != c.paneCol || row != c.pRow {
			t.Errorf("PaneAt(%d, %d) = %q %d,%d, want %q %d,%d", c.col, c.row, got, col, row, c.want, c.paneCol, c.pRow)
		}
	}
	for status, want := range map[string]int{"O\ton\ttop": 1, "O\toff\ttop": 0, "O\t3\tbottom": 0, "O\ton\tbottom": 0} {
		if got := tmux.ParseLayout(strings.ReplaceAll(status, "\t", "^|^")).Top; got != want {
			t.Errorf("%q: top %d, want %d", status, got, want)
		}
	}
}

// TestPaneLines checks a line tmux wrapped in a narrow pane comes back whole, with the
// layout of a split window.
func TestPaneLines(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)
	id, err := c.NewSession(ctx, "lines", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	long := "https://example.com/" + strings.Repeat("x", 100)
	argv := c.Argv("split-window", "-h", "-t", id, "-l", "30", "printf '%s\\n' "+long+"; sleep 30")
	if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil { //nolint:gosec // test
		t.Fatalf("split-window: %v: %s", err, out)
	}
	var layout *tmux.Layout
	for range 50 {
		if layout, err = c.WindowLayout(ctx, id); err != nil {
			t.Fatal(err)
		}
		if len(layout.Panes) == 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(layout.Panes) != 2 || layout.Panes[1].Width != 30 || layout.Panes[1].Left == 0 {
		t.Fatalf("layout: %+v", layout)
	}
	var lines []string
	for range 50 {
		lines, err = c.PaneLines(ctx, layout.Panes[1].ID)
		switch {
		case errors.Is(err, tmux.ErrCaptureCrashes):
			t.Skipf("not capturing on this tmux: %v", err)
		case err != nil:
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(lines, "\n"), long) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(strings.Join(lines, "\n"), long) {
		t.Fatalf("no joined line in %q", lines)
	}
	// EachPaneLine reads the same lines, with and without a control client.
	for _, control := range []bool{false, true} {
		c.SetControl(control)
		if _, err := c.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		var each []string
		err := c.EachPaneLine(ctx, layout.Panes[1].ID, 0, func(line []byte) { each = append(each, string(line)) })
		if err != nil {
			t.Fatal(err)
		}
		want, err := c.PaneLines(ctx, layout.Panes[1].ID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(each, want) {
			t.Errorf("control %v: EachPaneLine read %q, PaneLines %q", control, each, want)
		}
	}
}

// TestDefaultShell sets the server's default shell as sessions and windows are made.
func TestDefaultShell(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	c.SetDefaultShell(sh)
	id, err := c.NewSession(ctx, "shell", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, err := c.NewWindow(ctx, id, ""); err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	argv := c.Argv("show-options", "-gv", "default-shell")
	out, err := tmux.Command(ctx, argv).Output()
	if err != nil {
		t.Fatal(err)
	}
	// On Windows, a Cygwin tmux is given the shell's POSIX path.
	got := strings.TrimSpace(string(out))
	if !strings.HasPrefix(got, "/") || !strings.HasSuffix(strings.TrimSuffix(got, ".exe"), "/sh") {
		t.Errorf("default-shell is %q, set from %q", got, sh)
	}
}

func TestProgramName(t *testing.T) {
	for in, want := range map[string]string{
		`C:\\WINDOWS\\System32\\WindowsPowerShell\\v1.0\\powershell.exe`: "powershell",
		`C:\Windows\System32\cmd.EXE`:                                    "cmd",
		"bash":                                                           "bash",
		"logs -- tail":                                                   "logs -- tail",
		`C:\notes.txt`:                                                   `C:\notes.txt`,
		"/usr/bin/vim":                                                   "/usr/bin/vim",
	} {
		if got := tmux.ProgramName(in); got != want {
			t.Errorf("ProgramName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHasPaneOptions(t *testing.T) {
	for v, want := range map[string]bool{"2.7": false, "1.8": false, "3.0": true, "3.5a": true, "next-3.6": true, "": true} {
		if got := tmux.HasPaneOptions(v); got != want {
			t.Errorf("%q: got %v", v, got)
		}
	}
}

// TestServerExe checks a server before tmux 3.6 is run against with its own tmux, through
// /proc, and that once that server ends, commands go back to the tmux in PATH.
func TestServerExe(t *testing.T) {
	c := newTestClient(t)
	ctx := context.Background()
	if _, err := c.NewSession(ctx, "alpha", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	version, err := c.ServerVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var major, minor int
	_, _ = fmt.Sscanf(strings.TrimPrefix(version, "next-"), "%d.%d", &major, &minor)
	old := major < 3 || (major == 3 && minor < 6)
	if _, err := os.Stat("/proc/self/exe"); err != nil {
		old = false
	}
	if got := strings.HasPrefix(c.Argv()[0], "/proc/"); got != old {
		t.Fatalf("tmux %s: runs %s", version, c.Argv()[0])
	}
	snap, err := c.Snapshot(ctx)
	if err != nil || len(snap.Sessions) != 1 {
		t.Fatalf("snapshot: %v, %v", snap, err)
	}

	// Another server on the socket, after this one ends.
	argv := c.Argv("kill-server")
	if err := exec.Command(argv[0], argv[1:]...).Run(); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	_, _ = c.Snapshot(ctx) // may fail once, running the ended server's tmux
	if _, err := c.NewSession(ctx, "beta", t.TempDir()); err != nil {
		t.Fatalf("new session on a new server: %v", err)
	}
	if snap, err := c.Snapshot(ctx); err != nil || len(snap.Sessions) != 1 || snap.Sessions[0].Name != "beta" {
		t.Fatalf("snapshot on a new server: %v, %v", snap, err)
	}
}

// TestNewWindowAtEnd checks a new window goes after the last, not into a gap a closed
// window left between others.
func TestNewWindowAtEnd(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)
	id, err := c.NewSession(ctx, "end", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	gap, err := c.NewWindow(ctx, id, "")
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	if _, err := c.NewWindow(ctx, id, ""); err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	if out, err := tmux.Command(ctx, c.Argv("kill-window", "-t", gap)).CombinedOutput(); err != nil {
		t.Fatalf("kill-window: %v: %s", err, out)
	}
	win, err := c.NewWindow(ctx, id, "")
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	windows := snap.Session(id).Windows
	if got := windows[len(windows)-1].ID; got != win {
		t.Errorf("the last window is %s, not the new one, %s: %+v", got, win, windows)
	}
}
