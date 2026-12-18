package ui

import (
	"slices"

	"github.com/gotk3/gotk3/glib"
)

// Pages move between windows as panes do to a window of their own: the page is closed
// here and laid out again there, from what would be saved of it, its panes showing the
// same sessions, and waiting for any they were waiting for. A file preview, which
// isn't saved, stays behind.

// showStrip shows the page strip while the window has more than one page, or while a
// page or a session is dragged, so either can be dropped on it.
func (w *Window) showStrip() {
	w.strip.root.SetVisible(len(w.pages) > 1 || w.app.dragPage != nil || w.app.dragKey != "")
}

// showDropStrips shows, or hides again, every window's page strip as a drag starts or
// ends.
func (a *App) showDropStrips() {
	for w := range a.windows {
		w.showStrip()
		if a.dragPage == nil && a.dragKey == "" {
			w.showPageDrop(-1)
		}
	}
}

// dropPageOutside moves a page whose tab was dropped where nothing took it, at x, y on
// the screen: to the end of another window under the pointer, or, outside every window,
// to a new one there. It returns false for a drop on its own window, which leaves it.
func (w *Window) dropPageOutside(pg *page, x, y int) bool {
	if w.contains(x, y) {
		return false
	}
	for other := range w.app.windows {
		if other != w && other.contains(x, y) {
			glib.IdleAdd(func() { w.movePageTo(pg, other, len(other.pages)) })
			return true
		}
	}
	glib.IdleAdd(func() { w.movePageToNewWindow(pg, x, y) })
	return true
}

// takePage closes a page of the window, to be laid out again in another, and returns
// what's kept of it. A window's only page closes the window.
func (w *Window) takePage(pg *page) savedPage {
	saved := w.saveNode(pg.layout.root)
	if saved == nil {
		saved = &savedNode{}
	}
	taken := savedPage{Name: pg.name, Layout: saved}
	if len(w.pages) < 2 {
		w.window.Destroy()
	} else {
		w.recordLayout()
		w.closePage(pg)
	}
	return taken
}

// movePageTo moves a page of the window to another, at a gap between its pages, and
// shows it there.
func (w *Window) movePageTo(pg *page, to *Window, gap int) {
	if _, open := w.app.windows[to]; to == w || !open || !w.hasPage(pg) {
		return
	}
	saved := w.takePage(pg)
	to.recordLayout()
	first := newPane(to)
	moved := to.addPage(saved.Name, first, min(gap, len(to.pages)))
	to.restoreNode(moved.layout, first, saved.Layout)
	moved.active, moved.terminal = moved.layout.root.firstLeaf(), moved.layout.root.firstLeaf()
	to.showPage(moved)
	to.refresh()
	to.window.Present()
}

// movePageToNewWindow moves a page of the window to a new window at x, y on the screen,
// the size of this one. A window's only page has nothing to move from: the window moves.
func (w *Window) movePageToNewWindow(pg *page, x, y int) {
	width, height := w.window.GetSize()
	sidebar := w.sidebar.root.GetVisible()
	const grabOffset = 40                                 // so the pointer lands in the title bar
	x, y = max(x-grabOffset*4, 0), max(y-grabOffset/2, 0) //nolint:mnd // a little left of the pointer
	if len(w.pages) < 2 {
		w.window.Move(x, y)
		return
	}
	if !w.hasPage(pg) {
		return
	}
	saved := w.takePage(pg)
	nw := w.app.addWindow()
	nw.setSidebarVisible(sidebar)
	nw.restorePages([]savedPage{saved}, 0)
	nw.refresh()
	nw.window.Resize(width, height)
	nw.window.Move(x, y)
	nw.window.Present()
	nw.activePane.Focus()
}

// hasPage reports whether a page is still the window's.
func (w *Window) hasPage(pg *page) bool {
	return slices.Contains(w.pages, pg)
}

// newPageFor opens a session on a new page, at a gap between the pages, named after it,
// as when it's dropped on the page strip.
func (w *Window) newPageFor(key string, gap int) {
	name := ""
	if _, s := w.app.lookup(key); s != nil {
		name = s.Name
	}
	w.recordLayout()
	first := newPane(w)
	pg := w.addPage(name, first, min(gap, len(w.pages)))
	w.showPage(pg)
	first.Show(key)
	w.refresh()
	first.Focus()
}
