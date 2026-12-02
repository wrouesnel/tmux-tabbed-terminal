package ui

import "testing"

func TestMovedTo(t *testing.T) {
	for _, c := range []struct {
		from, gap, to int
		moved         bool
	}{
		{0, 0, 0, false}, {0, 1, 0, false}, {0, 2, 1, true}, {0, 3, 2, true},
		{2, 0, 0, true}, {2, 2, 2, false}, {2, 3, 2, false}, {1, 0, 0, true}, {-1, 0, -1, false},
	} {
		if to, moved := movedTo(c.from, c.gap); to != c.to || moved != c.moved {
			t.Errorf("movedTo(%d, %d) = %d, %v; want %d, %v", c.from, c.gap, to, moved, c.to, c.moved)
		}
	}
}

// TestSnapshotRename checks an older snapshot is made to name the pages and panes put
// back in place of closed ones.
func TestSnapshotRename(t *testing.T) {
	oldPage, newPage, kept := &page{id: 1}, &page{id: 2}, &page{id: 3}
	oldA, newA, b := &Pane{}, &Pane{}, &Pane{}
	snap := layoutSnapshot{current: oldPage, pages: []pageSnapshot{
		{page: oldPage, active: oldA, root: &nodeSnapshot{
			isSplit: true, first: &nodeSnapshot{pane: oldA}, second: &nodeSnapshot{pane: b},
		}},
		{page: kept, active: b, root: &nodeSnapshot{pane: b}},
	}}
	snap.rename(map[*page]*page{oldPage: newPage}, map[*Pane]*Pane{oldA: newA})
	if snap.current != newPage || snap.pages[0].page != newPage || snap.pages[1].page != kept {
		t.Error("pages not renamed")
	}
	if snap.pages[0].active != newA || snap.pages[0].root.first.pane != newA || snap.pages[0].root.second.pane != b {
		t.Error("panes not renamed")
	}
}
