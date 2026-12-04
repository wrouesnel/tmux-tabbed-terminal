package ui

import (
	"errors"
	"testing"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

func TestServerLost(t *testing.T) {
	failed := errors.New("exit status 1")
	none, some := &tmux.Snapshot{}, &tmux.Snapshot{Sessions: []*tmux.Session{{ID: "$1", Name: "a"}}}
	cases := []struct {
		snap *tmux.Snapshot
		err  error
		want bool
	}{
		{none, failed, true},
		{none, nil, false}, // the last session ended
		{some, failed, false},
		{nil, failed, false}, // the host couldn't be read
	}
	for i, c := range cases {
		if got := serverLost(c.snap, c.err); got != c.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}

func TestFindLost(t *testing.T) {
	a := &App{}
	h := &Host{Name: "box", snapshot: &tmux.Snapshot{Sessions: []*tmux.Session{
		{ID: "$0", Name: "other"}, {ID: "$3", Name: "work"}, {ID: "$7", Name: "work"},
	}}}
	a.hosts = []*Host{h}
	cases := map[lostSession]string{
		{host: "box", id: "$7", name: "work"}:       "box" + keySep + "$7", // same ID and name
		{host: "box", id: "$1", name: "work"}:       "box" + keySep + "$3", // same name
		{host: "box", id: "$0", name: "gone"}:       "",                    // a reused ID isn't enough
		{host: "elsewhere", id: "$3", name: "work"}: "",
	}
	for lost, want := range cases {
		if got := a.findLost(lost); got != want {
			t.Errorf("%+v: got %q, want %q", lost, got, want)
		}
	}
}

func TestMayReattachItself(t *testing.T) {
	p := &Pane{}
	if !p.mayReattachItself() {
		t.Fatal("first time refused")
	}
	if p.mayReattachItself() {
		t.Error("again at once allowed")
	}
	p.reattachedItself = p.reattachedItself.Add(-selfReattachGap)
	if !p.mayReattachItself() {
		t.Error("refused after the gap")
	}
}
