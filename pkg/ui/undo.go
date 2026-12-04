package ui

import (
	"slices"

	"github.com/gotk3/gotk3/gtk"
)

// undoLimit is how many changes to a window's layout can be undone.
const undoLimit = 50

// layoutSnapshot is a window's layout as it was before a change: its pages, in order,
// and which was shown.
type layoutSnapshot struct {
	pages   []pageSnapshot
	current *page
}

// pageSnapshot is a page as it was: its name, the tree of its panes, and its active pane.
type pageSnapshot struct {
	page   *page
	name   string
	root   *nodeSnapshot
	active *Pane
}

// nodeSnapshot is a pane or a split as it was. A pane keeps the pane itself, to put back
// while it's still open, and what it showed, to open again in a new pane once it's
// closed. A split keeps where its divider was.
type nodeSnapshot struct {
	pane     *Pane
	key      string
	want     wantedSession
	lost     lostSession
	fileHost string
	file     string
	splitDir gtk.Orientation
	position int
	first    *nodeSnapshot
	second   *nodeSnapshot
	isSplit  bool
}

// snapshotLayout records the window's layout as it now is.
func (w *Window) snapshotLayout() layoutSnapshot {
	w.storePage()
	snap := layoutSnapshot{current: w.page}
	for _, pg := range w.pages {
		snap.pages = append(snap.pages, pageSnapshot{
			page: pg, name: pg.name, root: snapshotNode(pg.layout.root), active: pg.active,
		})
	}
	return snap
}

func snapshotNode(n node) *nodeSnapshot {
	switch n := n.(type) {
	case *Pane:
		s := &nodeSnapshot{pane: n, want: n.want}
		switch {
		case n.lost.host != "" && !n.running:
			s.lost = n.lost
		case n.file != nil:
			s.fileHost, s.file = n.file.host, n.file.file
		case n.running:
			s.key = n.SessionKey()
		}
		return s
	case *split:
		return &nodeSnapshot{
			isSplit: true, splitDir: n.orientation, position: n.paned.GetPosition(),
			first: snapshotNode(n.first), second: snapshotNode(n.second),
		}
	}
	return nil
}

// recordLayout keeps the window's layout, before a change to it, to undo the change.
func (w *Window) recordLayout() {
	w.undo = append(w.undo, w.snapshotLayout())
	if len(w.undo) > undoLimit {
		w.undo = slices.Delete(w.undo, 0, len(w.undo)-undoLimit)
	}
	w.syncUndoAction()
}

// syncUndoAction enables Undo while there's a change to undo.
func (w *Window) syncUndoAction() {
	if a := w.actions["undo-layout"]; a != nil {
		a.SetEnabled(len(w.undo) > 0)
	}
}

// UndoLayout puts the window's layout back as it was before its last change: its pages,
// their order and names, its splits and their dividers. Panes still open are put back
// as they are, and closed ones open their sessions again.
func (w *Window) UndoLayout() {
	if len(w.undo) == 0 {
		return
	}
	snap := w.undo[len(w.undo)-1]
	w.undo = w.undo[:len(w.undo)-1]
	w.restoreSnapshot(snap)
	w.syncUndoAction()
}

// restoreSnapshot lays the window out as a snapshot says.
func (w *Window) restoreSnapshot(snap layoutSnapshot) {
	w.storePage()
	before := slices.Clone(w.pages)
	var old []*Pane
	for _, pg := range before {
		old = append(old, pg.layout.Panes()...)
		takeApart(pg.layout)
	}
	used := map[*Pane]bool{}
	panes := map[*Pane]*Pane{}
	pages := map[*page]*page{}
	var restored []*page
	for i, ps := range snap.pages {
		root := w.buildNode(ps.root, used, panes)
		pg := ps.page
		if slices.Contains(before, pg) {
			pg.layout.root = root
			pg.layout.panes = nil
			root.setParent(nil)
			pg.layout.area.PackStart(root.widget(), true, true, 0)
			pg.layout.area.ShowAll()
			pg.name = ps.name
		} else {
			pg = w.addPage(ps.name, root, i)
			pages[ps.page] = pg
		}
		pg.active = ps.active
		if p, ok := panes[ps.active]; ok {
			pg.active = p
		}
		if !slices.Contains(pg.layout.Panes(), pg.active) {
			pg.active = pg.layout.root.firstLeaf()
		}
		if !slices.Contains(pg.layout.Panes(), pg.terminal) {
			pg.terminal = pg.active
		}
		if !slices.Contains(pg.layout.Panes(), pg.preview) {
			pg.preview = nil
		}
		restored = append(restored, pg)
	}
	for _, p := range old {
		if !used[p] {
			p.close()
		}
	}
	for _, pg := range before {
		if !slices.Contains(restored, pg) {
			w.pageStack.Remove(pg.layout.area)
			w.strip.tabs.Remove(pg.tab.button)
		}
	}
	w.pages = restored
	for i, pg := range w.pages {
		w.strip.tabs.ReorderChild(pg.tab.button, i)
	}
	w.strip.root.SetVisible(len(w.pages) > 1)
	// Older snapshots name the pages and panes made again by their new ones.
	for i := range w.undo {
		w.undo[i].rename(pages, panes)
	}
	current := snap.current
	if pg, ok := pages[current]; ok {
		current = pg
	}
	if !slices.Contains(w.pages, current) {
		current = w.pages[0]
	}
	w.page = nil
	w.showPage(current)
}

// takeApart removes every pane and split of a layout from its widgets, to be put
// together again.
func takeApart(l *layout) {
	var apart func(n node)
	apart = func(n node) {
		if s, ok := n.(*split); ok {
			s.paned.Remove(s.first.widget())
			s.paned.Remove(s.second.widget())
			apart(s.first)
			apart(s.second)
		}
		n.setParent(nil)
	}
	l.area.Remove(l.root.widget())
	apart(l.root)
	l.panes = nil
}

// buildNode makes a snapshot's node again: its pane, if still open and not already put
// back, or a new pane showing what it showed; or a split of its nodes. panes gets each
// pane made again, by the one it replaces.
func (w *Window) buildNode(n *nodeSnapshot, used map[*Pane]bool, panes map[*Pane]*Pane) node {
	if n.isSplit {
		first, second := w.buildNode(n.first, used, panes), w.buildNode(n.second, used, panes)
		paned, _ := gtk.PanedNew(n.splitDir)
		paned.SetWideHandle(true)
		s := &split{paned: paned, first: first, second: second, orientation: n.splitDir}
		paned.Pack1(first.widget(), true, false)
		paned.Pack2(second.widget(), true, false)
		first.setParent(s)
		second.setParent(s)
		paned.SetPosition(n.position)
		paned.ShowAll()
		return s
	}
	if p := n.pane; p != nil && !p.closed && !used[p] {
		used[p] = true
		return p
	}
	p := newPane(w)
	used[p] = true
	if n.pane != nil {
		panes[n.pane] = p
	}
	switch {
	case n.file != "":
		p.showFile(n.fileHost, n.file)
	case n.want.host != "":
		w.awaitSession(p, n.want.host, n.want.name)
	case n.lost.host != "":
		p.lost = n.lost
		p.reattachLost()
	case n.key != "":
		if _, s := w.app.lookup(n.key); s != nil {
			p.Show(n.key)
		} else {
			p.showEmpty("Not running", "The session this pane showed is no longer running.", false)
		}
	default:
		p.showEmpty("Empty pane", "Choose a session from the list, or start a new one.", false)
	}
	return p
}

// rename has a snapshot name pages and panes made again by their new ones.
func (s *layoutSnapshot) rename(pages map[*page]*page, panes map[*Pane]*Pane) {
	if pg, ok := pages[s.current]; ok {
		s.current = pg
	}
	for i := range s.pages {
		ps := &s.pages[i]
		if pg, ok := pages[ps.page]; ok {
			ps.page = pg
		}
		if p, ok := panes[ps.active]; ok {
			ps.active = p
		}
		ps.root.rename(panes)
	}
}

func (n *nodeSnapshot) rename(panes map[*Pane]*Pane) {
	if n == nil {
		return
	}
	if p, ok := panes[n.pane]; ok {
		n.pane = p
	}
	n.first.rename(panes)
	n.second.rename(panes)
}
