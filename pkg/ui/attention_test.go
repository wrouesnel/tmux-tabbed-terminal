package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// attentionApp returns an application with a local host and a remote one, whose
// sessions are given, without windows.
func attentionApp(local, remote []*tmux.Session) *App {
	return &App{
		cfg:     DefaultConfig(),
		windows: map[*Window]struct{}{},
		hosts: []*Host{
			{Name: LocalHost, snapshot: &tmux.Snapshot{Sessions: local}},
			{Name: "gpu-box", snapshot: &tmux.Snapshot{Sessions: remote}},
		},
	}
}

// asking returns a session with one window, which asks for attention with reason, or
// rang the bell.
func asking(id, name, reason string, bell bool) *tmux.Session {
	return &tmux.Session{ID: id, Name: name, Windows: []tmux.Window{
		{ID: "@" + id, Active: true, Attention: reason, Bell: bell},
	}}
}

func TestUpdateAttention(t *testing.T) {
	docs := asking("$1", "docs", "", false)
	eval := asking("$2", "eval", "Claude needs your permission", false)
	train := asking("$3", "train", "", true)
	a := attentionApp([]*tmux.Session{docs}, []*tmux.Session{eval, train})
	start := time.Unix(1000, 0)

	if !a.updateAttention(start) {
		t.Fatal("first request: reported no change")
	}
	if got := a.attentionCount(); got != 1 {
		t.Fatalf("requests: got %d, want only eval's (bells don't count by default)", got)
	}
	evalKey := a.key("gpu-box", "$2")
	if reason, ok := a.attentionReason(evalKey); !ok || reason != "Claude needs your permission" {
		t.Fatalf("eval's request: got %q, %v", reason, ok)
	}
	if a.updateAttention(start.Add(time.Second)) {
		t.Error("same requests again: reported a change")
	}

	// Bells count once chosen; the older request stays first.
	on := true
	a.state.Attention.Bell = &on
	docs.Windows[0].Attention = "Claude is waiting for your input"
	if !a.updateAttention(start.Add(2 * time.Second)) {
		t.Fatal("new requests: reported no change")
	}
	keys := []string{}
	for _, r := range a.attn.requests {
		keys = append(keys, r.key+"="+r.reason)
	}
	want := []string{
		evalKey + "=Claude needs your permission",
		a.key(LocalHost, "$1") + "=Claude is waiting for your input",
		a.key("gpu-box", "$3") + "=" + bellReason,
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("requests: got %v, want %v: the oldest first, then by host", keys, want)
	}
	if got := a.attentionTitle(); got != "3 sessions need attention" {
		t.Errorf("title: got %q", got)
	}

	// A dismissed request stays hidden until it changes.
	a.attn.dismissed[evalKey] = "Claude needs your permission"
	a.updateAttention(start.Add(3 * time.Second))
	if _, ok := a.attentionReason(evalKey); ok {
		t.Error("dismissed request still listed")
	}
	eval.Windows[0].Attention = "Claude is waiting for your input"
	a.updateAttention(start.Add(4 * time.Second))
	if reason, ok := a.attentionReason(evalKey); !ok || reason != "Claude is waiting for your input" {
		t.Errorf("new request after a dismissed one: got %q, %v", reason, ok)
	}
	// Once the session stops asking, what was dismissed is forgotten.
	eval.Windows[0].Attention = ""
	a.attn.dismissed[evalKey] = "old"
	a.updateAttention(start.Add(5 * time.Second))
	if _, ok := a.attn.dismissed[evalKey]; ok {
		t.Error("dismissed request of a session no longer asking was kept")
	}

	// Without the title bar choice, it says nothing.
	off := false
	a.state.Attention.TitleBar = &off
	if got := a.attentionTitle(); got != "" {
		t.Errorf("title with the title bar turned off: got %q", got)
	}
}

// TestUpdateAttentionAllocations checks a poll that finds the same requests, as most
// do, allocates nothing: it runs every second for every host.
func TestUpdateAttentionAllocations(t *testing.T) {
	a := attentionApp([]*tmux.Session{asking("$1", "docs", "waiting", false), asking("$2", "x", "", false)},
		[]*tmux.Session{asking("$3", "eval", "", true)})
	now := time.Unix(1000, 0)
	a.updateAttention(now)
	a.updateAttention(now)
	if n := testing.AllocsPerRun(100, func() { a.updateAttention(now) }); n != 0 {
		t.Errorf("a poll finding the same requests allocated %v times", n)
	}
}

func TestAttentionPrefsOver(t *testing.T) {
	off, viewing := false, clearOnViewing
	got := AttentionPrefs{MoveToTop: &off, Clear: &viewing}.over(DefaultConfig().Attention)
	want := AttentionConfig{MoveToTop: false, Highlight: true, TitleBar: true, Clear: clearOnViewing, ClaudeHooks: true}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAttentionSubtitle(t *testing.T) {
	if got := attentionSubtitle("gpu-box", "Claude needs\nyour  permission", true); got != "gpu-box · Claude needs your permission" {
		t.Errorf("several hosts: got %q", got)
	}
	if got := attentionSubtitle("local", "waiting", false); got != "waiting" {
		t.Errorf("one host: got %q", got)
	}
}

// TestWithAttention checks a window's title keeps naming its session while sessions need
// attention, so taskbars and window lists can tell windows apart.
func TestWithAttention(t *testing.T) {
	for _, c := range []struct{ title, subtitle, attention, window, sub string }{
		{"build", "vim", "", "build", "vim"},
		{"build", "vim", "2 sessions need attention", "build · 2 sessions need attention", "2 sessions need attention · vim"},
		{"build", "", "1 session needs attention", "build · 1 session needs attention", "1 session needs attention"},
	} {
		window, sub := withAttention(c.title, c.subtitle, c.attention)
		if window != c.window || sub != c.sub {
			t.Errorf("%+v: got %q, %q", c, window, sub)
		}
	}
}
