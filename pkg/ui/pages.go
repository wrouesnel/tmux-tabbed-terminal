package ui

import (
	"slices"
	"strconv"

	"github.com/gotk3/gotk3/gdk"
	"github.com/gotk3/gotk3/glib"
	"github.com/gotk3/gotk3/gtk"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/gtkx"
)

// page is one of a window's pages: an arrangement of split panes of its own, any of
// them showing any session from any host. A session may be on several pages. While a
// page is shown, the window's layout and active, terminal and preview panes are its own;
// the page keeps them while another is shown.
type page struct {
	// id names the page in actions; it isn't reused within the window.
	id     int
	name   string
	layout *layout
	// active, terminal and preview are the window's panes of the same names, kept while
	// the page isn't shown.
	active, terminal, preview *Pane
	tab                       *pageTab
}

// pageTab is a page's tab in the window's page strip: its name, how many sessions it
// shows, and how many of them ask for attention.
type pageTab struct {
	button    *gtk.Button
	name      *gtk.Label
	count     *gtk.Label
	attention *gtk.Label
	// shown is what it last showed, so a refresh that changes nothing leaves GTK alone.
	shown struct {
		set              bool
		name             string
		sessions, asking int
		current          bool
	}
}

// pageStrip is the row of page tabs above the panes. It's shown while the window has
// more than one page.
type pageStrip struct {
	root *gtk.Box
	tabs *gtk.Box
}

// newPageStrip builds the page strip, with a button which adds a page.
func newPageStrip(w *Window) *pageStrip {
	s := &pageStrip{}
	s.root, _ = gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, 0)
	addClass(s.root, "ttt-page-strip")
	addClass(s.root, "ttt-nav")
	s.tabs, _ = gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, 0)
	add, _ := gtk.ButtonNewFromIconName("list-add-symbolic", gtk.ICON_SIZE_MENU)
	add.SetRelief(gtk.RELIEF_NONE)
	add.SetFocusOnClick(false)
	add.SetTooltipText("New Page (Ctrl+Shift+P)")
	add.SetActionName("win.new-page")
	addClass(add, "ttt-tab-new")
	s.root.PackStart(s.tabs, false, false, 0)
	s.root.PackStart(add, false, false, 0)
	s.root.ShowAll()
	s.root.SetNoShowAll(true)
	s.root.Hide()
	return s
}

// newPageTab makes a page's tab, which shows the page when clicked and offers to rename
// or close it on a right click.
func (w *Window) newPageTab(pg *page) *pageTab {
	t := &pageTab{}
	t.button, _ = gtk.ButtonNew()
	t.button.SetRelief(gtk.RELIEF_NONE)
	t.button.SetFocusOnClick(false)
	addClass(t.button, "ttt-tab")
	addClass(t.button, "ttt-page-tab")
	t.name, _ = gtk.LabelNew("")
	t.count, _ = gtk.LabelNew("")
	addClass(t.count, "ttt-page-count")
	t.attention, _ = gtk.LabelNew("")
	addClass(t.attention, "ttt-page-attention")
	box, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, rowSpacing)
	box.PackStart(t.name, false, false, 0)
	box.PackStart(t.count, false, false, 0)
	box.PackStart(t.attention, false, false, 0)
	t.button.Add(box)
	t.button.ShowAll()
	t.attention.SetNoShowAll(true)
	t.attention.Hide()
	t.button.Connect("clicked", func() { w.showPage(pg) })
	// Tabs are dragged along the strip to reorder the pages, to another window's strip,
	// or out of the window, to move the page.
	t.button.DragSourceSet(gdk.BUTTON1_MASK, pageDragTargets(), gdk.ACTION_MOVE)
	t.button.Connect("drag-begin", func(_ interface{}, ctx interface{}) {
		w.app.dragPage, w.app.dragFrom = pg, w
		gtkx.DragSetIconName(ctx, "view-paged-symbolic")
		w.app.showDropStrips()
	})
	t.button.Connect("drag-failed", func(_ interface{}, _ interface{}, result interface{}) bool {
		if w.app.dragPage != pg || enumValue(result) != dragResultNoTarget {
			return false
		}
		x, y, ok := pointerPosition()
		if !ok {
			return false
		}
		return w.dropPageOutside(pg, x, y)
	})
	t.button.Connect("drag-end", func() {
		w.app.dragPage, w.app.dragFrom = nil, nil
		w.app.showDropStrips()
	})
	t.button.Connect("button-press-event", func(_ interface{}, ev *gdk.Event) bool {
		b := gdk.EventButtonNewFromEvent(ev)
		switch {
		case b.Button() == gdk.BUTTON_SECONDARY && b.Type() == gdk.EVENT_BUTTON_PRESS:
			w.popupPageMenu(pg, b)
			return true
		case b.Button() == gdk.BUTTON_PRIMARY && b.Type() == gdk.EVENT_2BUTTON_PRESS:
			glib.IdleAdd(func() { w.renamePage(pg) })
			return true
		}
		return false
	})
	return t
}

// update shows a page's name, how many sessions it shows and how many ask for attention.
func (t *pageTab) update(name string, sessions, asking int, current bool) {
	was := t.shown
	if !was.set || was.name != name {
		t.name.SetText(name)
	}
	if !was.set || was.sessions != sessions {
		t.count.SetText(strconv.Itoa(sessions))
		t.button.SetTooltipText(name + ": " + plural(sessions, "session", "sessions"))
	}
	if !was.set || was.asking != asking {
		t.attention.SetText(strconv.Itoa(asking))
		t.attention.SetVisible(asking > 0)
		setClass(t.button, "ttt-attention", asking > 0)
	}
	if !was.set || was.current != current {
		setClass(t.button, "ttt-selected", current)
	}
	t.shown.set, t.shown.name, t.shown.sessions, t.shown.asking, t.shown.current = true, name, sessions, asking, current
}

// pageDragTarget is the drag type of a page tab dragged along a strip. Drops come only
// from the application, which knows the page, so no data is transferred.
const pageDragTarget = "application/x-tmux-tabbed-terminal-page"

func pageDragTargets() []gtk.TargetEntry {
	te, err := gtk.TargetEntryNew(pageDragTarget, gtk.TARGET_SAME_APP, 0)
	if err != nil {
		return nil
	}
	return []gtk.TargetEntry{*te}
}

// takePageDrops has the strip take page tabs, from this window or another, and sessions
// dropped anywhere on it, at the gap nearest the pointer, marked while one is dragged
// over it. A session dropped opens on a new page there.
func (w *Window) takePageDrops() {
	tabs := w.strip.root
	tabs.DragDestSet(0, append(pageDragTargets(), dragTargets()...), gdk.ACTION_MOVE|dropAction)
	tabs.Connect("drag-motion", func(_ interface{}, ctx interface{}, x, _ int, time uint) bool {
		action := gdk.ACTION_MOVE
		switch {
		case w.app.dragPage != nil:
		case w.app.dragKey != "":
			action = dropAction
		default:
			gtkx.DragStatus(ctx, 0, time)
			return false
		}
		w.showPageDrop(w.pageGapAt(x))
		gtkx.DragStatus(ctx, action, time)
		return true
	})
	tabs.Connect("drag-leave", func() { w.showPageDrop(-1) })
	tabs.Connect("drag-drop", func(_ interface{}, ctx interface{}, x, _ int, time uint) bool {
		pg, from, key, gap := w.app.dragPage, w.app.dragFrom, w.app.dragKey, w.pageGapAt(x)
		gtkx.DragFinish(ctx, pg != nil || key != "", time)
		w.showPageDrop(-1)
		switch {
		case pg != nil && from == w:
			glib.IdleAdd(func() { w.movePage(pg, gap) })
		case pg != nil && from != nil:
			glib.IdleAdd(func() { from.movePageTo(pg, w, gap) })
		case key != "":
			glib.IdleAdd(func() { w.newPageFor(key, gap) })
		}
		return true
	})
}

// pageGapAt returns the gap between page tabs nearest x in the strip: 0 before the
// first, len(pages) after the last.
func (w *Window) pageGapAt(x int) int {
	for i, pg := range w.pages {
		left, _, err := pg.tab.button.TranslateCoordinates(w.strip.root, 0, 0)
		if err == nil && x < left+pg.tab.button.GetAllocatedWidth()/2 {
			return i
		}
	}
	return len(w.pages)
}

// showPageDrop marks the gap a dragged page tab would drop in, or none for -1, with a
// line on the side of the tab next to it.
func (w *Window) showPageDrop(gap int) {
	for i, pg := range w.pages {
		setClass(pg.tab.button, "ttt-drop-before", gap == i)
		setClass(pg.tab.button, "ttt-drop-after", gap == len(w.pages) && i == len(w.pages)-1)
	}
}

// movePage moves a page to a gap between the tabs, as a dragged tab is dropped.
func (w *Window) movePage(pg *page, gap int) {
	from := slices.Index(w.pages, pg)
	to, moved := movedTo(from, gap)
	if !moved {
		return
	}
	w.recordLayout()
	w.pages = slices.Insert(slices.Delete(w.pages, from, from+1), to, pg)
	w.strip.tabs.ReorderChild(pg.tab.button, to)
	w.refresh()
}

// movedTo returns the index an item at from ends up at when dropped in a gap, 0 before
// the first item, and whether that moves it.
func movedTo(from, gap int) (int, bool) {
	to := gap
	if from < gap {
		to--
	}
	return to, from >= 0 && to != from
}

// popupPageMenu shows a page tab's menu.
func (w *Window) popupPageMenu(pg *page, ev *gdk.EventButton) {
	target := glib.VariantFromString(strconv.Itoa(pg.id))
	menu := glib.MenuNew()
	for _, item := range []struct{ label, action string }{
		{"Rename Page…", "win.page-rename"},
		{"Close Page", "win.page-close"},
	} {
		mi := glib.MenuItemNewWithLabel(item.label)
		mi.SetActionAndTargetValue(item.action, target)
		menu.AppendItem(mi)
	}
	popover, err := gtk.PopoverNewFromModel(pg.tab.button, &menu.MenuModel)
	if err != nil {
		return
	}
	rect := gdk.Rectangle{}
	rect.SetX(int(ev.X()))
	rect.SetY(int(ev.Y()))
	rect.SetWidth(1)
	rect.SetHeight(1)
	popover.SetPointingTo(rect)
	popover.SetPosition(gtk.POS_BOTTOM)
	popover.Popup()
}

// addPage adds a page with a pane, or a tree of them, to the window, at an index of its
// pages, and returns it. It isn't shown until showPage.
func (w *Window) addPage(name string, first node, at int) *page {
	w.nextPageID++
	if name == "" {
		name = "Page " + strconv.Itoa(len(w.pages)+1)
	}
	pg := &page{id: w.nextPageID, name: name, layout: newLayout(first), active: first.firstLeaf()}
	pg.terminal = pg.active
	pg.layout.area.ShowAll()
	w.pageStack.AddNamed(pg.layout.area, strconv.Itoa(pg.id))
	pg.tab = w.newPageTab(pg)
	w.pages = slices.Insert(w.pages, at, pg)
	w.strip.tabs.PackStart(pg.tab.button, false, false, 0)
	w.strip.tabs.ReorderChild(pg.tab.button, at)
	w.showStrip()
	return pg
}

// NewPage adds an empty page after the last and shows it.
func (w *Window) NewPage() {
	w.recordLayout()
	first := newPane(w)
	first.showEmpty("Empty page", "Choose a session from the list, or start a new one.", false)
	w.showPage(w.addPage("", first, len(w.pages)))
	first.Focus()
}

// storePage keeps the window's panes in the current page, before another is shown.
func (w *Window) storePage() {
	if w.page != nil {
		w.page.active, w.page.terminal, w.page.preview = w.activePane, w.terminalPane, w.previewPane
	}
}

// showPage shows a page of the window, with its panes as they were.
func (w *Window) showPage(pg *page) {
	if pg == w.page || pg == nil {
		return
	}
	w.storePage()
	w.page = pg
	w.layout, w.activePane, w.terminalPane, w.previewPane = pg.layout, pg.active, pg.terminal, pg.preview
	w.pageStack.SetVisibleChildName(strconv.Itoa(pg.id))
	w.activePane.Focus()
	w.refresh()
}

// cyclePage shows the next or previous page.
func (w *Window) cyclePage(delta int) {
	if len(w.pages) < 2 {
		return
	}
	i := slices.Index(w.pages, w.page)
	w.showPage(w.pages[(i+delta+len(w.pages))%len(w.pages)])
}

// pageByID returns the window's page with an ID, as page actions name it, or nil.
func (w *Window) pageByID(id string) *page {
	for _, pg := range w.pages {
		if strconv.Itoa(pg.id) == id {
			return pg
		}
	}
	return nil
}

// pageOf returns the page a pane is on, or nil.
func (w *Window) pageOf(p *Pane) *page {
	for _, pg := range w.pages {
		if slices.Contains(pg.layout.Panes(), p) {
			return pg
		}
	}
	return nil
}

// renamePage asks for a new name for a page.
func (w *Window) renamePage(pg *page) {
	if name, ok := w.askName("Rename Page", pg.name); ok && name != pg.name {
		w.recordLayout()
		pg.name = name
		w.refresh()
	}
}

// closePage closes a page and its panes. The sessions keep running. The last page can't
// be closed: closing the window does that.
func (w *Window) closePage(pg *page) {
	i := slices.Index(w.pages, pg)
	if i < 0 || len(w.pages) < 2 {
		return
	}
	if pg == w.page {
		// The next page, or the previous for the last.
		next := w.pages[max(i-1, 0)]
		if i+1 < len(w.pages) {
			next = w.pages[i+1]
		}
		w.showPage(next)
	}
	for _, p := range pg.layout.Panes() {
		p.close()
	}
	w.pages = slices.Delete(w.pages, i, i+1)
	w.pageStack.Remove(pg.layout.area)
	w.strip.tabs.Remove(pg.tab.button)
	w.showStrip()
	w.refresh()
}

// allPanes returns the panes of every page of the window. The slice is good until the
// next call.
func (w *Window) allPanes() []*Pane {
	if len(w.pages) <= 1 {
		return w.panes()
	}
	all := w.everyPane[:0]
	for _, pg := range w.pages {
		all = append(all, pg.layout.Panes()...)
	}
	w.everyPane = all
	return all
}

// pageShowing returns the first page other than the current one with a pane showing a
// session, and the pane, or nils.
func (w *Window) pageShowing(key string) (*page, *Pane) {
	for _, pg := range w.pages {
		if pg == w.page {
			continue
		}
		for _, p := range pg.layout.Panes() {
			if p.running && p.file == nil && p.SessionKey() == key {
				return pg, p
			}
		}
	}
	return nil, nil
}

// updatePageTabs shows each page's name, sessions and requests for attention on its tab,
// and the current page as selected.
func (w *Window) updatePageTabs() {
	if len(w.pages) < 2 {
		return
	}
	seen := reuse(&w.pageSessions)
	for _, pg := range w.pages {
		clear(seen)
		asking := 0
		for _, p := range pg.layout.Panes() {
			if !p.running || p.file != nil || seen[p.SessionKey()] {
				continue
			}
			seen[p.SessionKey()] = true
			if _, ok := w.app.attentionReason(p.SessionKey()); ok {
				asking++
			}
		}
		pg.tab.update(pg.name, len(seen), asking, pg == w.page)
	}
}
