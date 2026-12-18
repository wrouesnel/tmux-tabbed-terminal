package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gotk3/gotk3/gdk"
	"github.com/gotk3/gotk3/glib"
	"github.com/gotk3/gotk3/gtk"
	"github.com/gotk3/gotk3/pango"
	"github.com/pkg/errors"
	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/gtkx"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/sshconfig"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
	"github.com/wrouesnel/tmux-tabbed-terminal/version"
)

const (
	defaultWindowWidth  = 1100
	defaultWindowHeight = 680
	// minMovedWidth and minMovedHeight are the smallest a pane moved to a window of its
	// own opens.
	minMovedWidth  = 480
	minMovedHeight = 320
	// previewWindowWidth and previewWindowHeight are the size a file previewed in a window
	// of its own opens at.
	previewWindowWidth  = 760
	previewWindowHeight = 820
	// tabShortcuts is how many tabs have Alt+number shortcuts.
	tabShortcuts = 9
)

// Window is a terminal window: the session list on the left and a tree of panes on the
// right.
type Window struct {
	app    *App
	window *gtk.ApplicationWindow
	header *gtk.HeaderBar

	outer   *gtk.Paned
	sidebar *sidebar
	// inner holds the content and the file shelf, which is on the side opposite the
	// session list.
	inner       *gtk.Paned
	shelf       *shelf
	shelfAction *glib.SimpleAction
	// reattachAll reattaches every pane offering to reattach its session. It shows while
	// one of the window's panes does.
	reattachAll       *gtk.Button
	reattachAllAction *glib.SimpleAction
	// content is the terminal side of the window: the tab bar over the panes.
	content *gtk.Box
	// main is the content with the download toast over it.
	main *gtk.Overlay
	tabs *tabBar
	// pages are the window's pages, in order, page the one shown, in pageStack, and strip
	// their tabs. layout is the shown page's.
	pages      []*page
	page       *page
	pageStack  *gtk.Stack
	strip      *pageStrip
	nextPageID int
	layout     *layout
	activePane *Pane
	// previewPane is the pane which last previewed a file, where the next file previewed
	// goes too. terminalPane is the last active pane which wasn't a preview: while a
	// preview is active, the title and tab bar go on showing its session.
	previewPane  *Pane
	terminalPane *Pane
	// contextLink is the link the terminal menu was last opened on, if any.
	contextLink link
	// downloads tells of finished downloads, and downloadsView, in the title bar, shows
	// them all, with the progress of those running.
	downloads     *downloadBar
	downloadsView *downloadsView
	// update offers a restart once a new version is installed.
	update *gtk.Button

	actions       map[string]*glib.SimpleAction
	sidebarAction *glib.SimpleAction
	groupAction   *glib.SimpleAction
	tabsAction    *glib.SimpleAction
	fullscreen    bool
	// status replaces the title bar subtitle while something is in progress.
	status string
	// shown is refresh's scratch space for the sessions in the window's panes, and
	// subtitleOf what the last session subtitle was made from, with it: refresh runs on
	// polls, and making them each time was a steady source of garbage on long runs.
	shown      map[string]bool
	subtitleOf windowSubtitleOf
	// everyPane is allPanes' result, and pageSessions updatePageTabs' scratch space.
	everyPane    []*Pane
	pageSessions map[string]bool
	// hooksOffered is refresh's scratch space: the hosts a pane offers Claude Code's hooks
	// for, so only one pane of the window does.
	hooksOffered map[string]bool
	// resumableWarned is refresh's scratch space too: the hosts a pane warns don't
	// survive a crash of their tmux server.
	resumableWarned map[string]bool
	// undo holds the window's layouts before its last changes, the last last.
	undo []layoutSnapshot
}

func newWindow(app *App) *Window {
	w := &Window{app: app, actions: map[string]*glib.SimpleAction{}}

	w.window, _ = gtk.ApplicationWindowNew(app.gtkApp)
	w.window.SetDefaultSize(defaultWindowWidth, defaultWindowHeight)
	w.window.SetTitle(version.Name)
	w.window.SetIconName(IconName)
	addClass(w.window, "ttt-window")

	w.header = w.buildHeaderBar()
	w.window.SetTitlebar(w.header)

	w.sidebar = newSidebar(w)
	w.strip = newPageStrip(w)
	w.pageStack, _ = gtk.StackNew()
	first := newPane(w)
	w.page = w.addPage("", first, 0)
	w.layout = w.page.layout
	w.activePane, w.terminalPane = first, first
	w.tabs = newTabBar(w)
	w.tabs.wanted = true
	w.content, _ = gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	w.content.PackStart(w.strip.root, false, false, 0)
	w.content.PackStart(w.tabs.root, false, false, 0)
	w.content.PackStart(w.pageStack, true, true, 0)
	// The download toast floats over the content, so that showing it doesn't move or
	// resize the terminals.
	w.downloads = newDownloadBar(w)
	w.main, _ = gtk.OverlayNew()
	w.main.Add(w.content)
	w.main.AddOverlay(w.downloads.bar)
	w.placeTabs()

	w.shelf = newShelf(w)
	w.inner, _ = gtk.PanedNew(gtk.ORIENTATION_HORIZONTAL)
	w.outer, _ = gtk.PanedNew(gtk.ORIENTATION_HORIZONTAL)
	w.placeSidebar()
	w.window.Add(w.outer)

	w.installActions()
	w.syncUndoAction()
	w.takePageDrops()
	w.window.ShowAll()
	// The shelf shows as chosen once a session is shown: hidden till then, unless always.
	w.setShelfVisible(app.shelfShow() == shelfShowAlways)
	w.showUpdate()
	return w
}

// buildHeaderBar builds the title bar: the sidebar toggle and new page on the left, split
// and the menu on the right. New sessions are made from the session list.
func (w *Window) buildHeaderBar() *gtk.HeaderBar {
	hb, _ := gtk.HeaderBarNew()
	hb.SetShowCloseButton(true)
	hb.SetTitle(version.Name)

	sidebarBtn, _ := gtk.ToggleButtonNew()
	sidebarIcon, _ := gtk.ImageNewFromIconName(firstIcon("sidebar-show-symbolic", "view-sidebar-start-symbolic",
		"view-list-symbolic"), gtk.ICON_SIZE_BUTTON)
	sidebarBtn.SetImage(sidebarIcon)
	sidebarBtn.SetActionName("win.show-sidebar")
	sidebarBtn.SetTooltipText("Show Sessions (Ctrl+Shift+S)")
	hb.PackStart(sidebarBtn)

	pageBtn, _ := gtk.ButtonNewFromIconName(firstIcon("tab-new-symbolic", "list-add-symbolic"), gtk.ICON_SIZE_BUTTON)
	pageBtn.SetActionName("win.new-page")
	pageBtn.SetTooltipText("New Page (Ctrl+Shift+P)")
	hb.PackStart(pageBtn)

	menuBtn, _ := gtk.MenuButtonNew()
	menuIcon, _ := gtk.ImageNewFromIconName("open-menu-symbolic", gtk.ICON_SIZE_BUTTON)
	menuBtn.SetImage(menuIcon)
	menuBtn.SetMenuModel(mainMenu())
	menuBtn.SetTooltipText("Menu")
	// Copy and Paste in the menu follow the focused pane as it opens.
	menuBtn.Connect("toggled", func() {
		if menuBtn.GetActive() {
			w.updateActionState()
		}
	})
	hb.PackEnd(menuBtn)

	shelfBtn, _ := gtk.ToggleButtonNew()
	shelfIcon, _ := gtk.ImageNewFromIconName(firstIcon("view-sidebar-end-symbolic", "image-x-generic-symbolic"),
		gtk.ICON_SIZE_BUTTON)
	shelfBtn.SetImage(shelfIcon)
	shelfBtn.SetActionName("win.show-shelf")
	shelfBtn.SetTooltipText("Show File Shelf (Ctrl+Shift+I)")
	hb.PackEnd(shelfBtn)

	splitBtn, _ := gtk.ButtonNewFromIconName(firstIcon("view-dual-symbolic", "view-paged-symbolic"),
		gtk.ICON_SIZE_BUTTON)
	splitBtn.SetActionName("win.split-right")
	splitBtn.SetTooltipText("Split Right (Ctrl+Shift+E)")
	hb.PackEnd(splitBtn)

	w.downloadsView = newDownloadsView(w)
	hb.PackEnd(w.downloadsView.button)

	w.update = w.newUpdateButton()
	hb.PackEnd(w.update)

	w.reattachAll, _ = gtk.ButtonNewWithLabel("Reattach All")
	w.reattachAll.SetActionName("win.reattach-all")
	w.reattachAll.SetTooltipText("Reattach every pane showing a detached or disconnected session, in all windows")
	w.reattachAll.SetNoShowAll(true)
	hb.PackEnd(w.reattachAll)
	return hb
}

// firstIcon returns the first icon the theme has, or the last one given.
func firstIcon(names ...string) string {
	if theme, err := gtk.IconThemeGetDefault(); err == nil {
		for _, name := range names {
			if theme.HasIcon(name) {
				return name
			}
		}
	}
	return names[len(names)-1]
}

// installActions adds the window actions used by menus, buttons and shortcuts.
func (w *Window) installActions() {
	m := w.window.IActionMap
	add := func(name string, fn func()) {
		w.actions[name] = addAction(m, name, fn)
	}
	addStr := func(name string, fn func(string)) {
		w.actions[name] = addStringAction(m, name, fn)
	}

	add("new-session", func() { w.PromptNewSession(w.activePane, nil) })
	add("split-right", func() { w.SplitActive(gtk.ORIENTATION_HORIZONTAL) })
	add("split-down", func() { w.SplitActive(gtk.ORIENTATION_VERTICAL) })
	add("close-pane", func() { w.closePaneAsked(w.activePane) })
	add("undo-layout", w.UndoLayout)
	add("new-page", w.NewPage)
	add("save-layout", w.SaveLayout)
	add("save-layout-as", w.SaveLayoutAs)
	add("open-saved-layout", w.OpenSavedLayout)
	add("open-layout", w.OpenLayout)
	add("next-page", func() { w.cyclePage(1) })
	add("prev-page", func() { w.cyclePage(-1) })
	add("rename-page", func() { w.renamePage(w.page) })
	add("close-page", func() { w.closePageAsked(w.page) })
	addStr("page-rename", func(id string) { w.renamePage(w.pageByID(id)) })
	addStr("page-close", func(id string) { w.closePageAsked(w.pageByID(id)) })
	add("copy", func() { w.activePane.copySelection() })
	add("paste", func() { w.activePane.term.PasteClipboard() })
	add("open-link", func() { w.openLinkFile(w.contextLink) })
	add("open-link-local", func() { w.openLink(w.contextLink.localURI) })
	add("download-link-remote", func() { w.downloadLink(w.contextLink.remoteLink()) })
	add("preview-link", func() { w.previewFile(w.contextLink.host, w.contextLink.file) })
	add("preview-link-window", func() { w.app.NewPreviewWindow(w.contextLink.host, w.contextLink.file, 0, 0, false) })
	add("download-link", func() { w.downloadLink(w.contextLink) })
	add("download-link-as", func() { w.downloadLinkAs(w.contextLink) })
	add("copy-link", func() {
		if clip, err := gtk.ClipboardGet(gdk.SELECTION_CLIPBOARD); err == nil {
			clip.SetText(w.contextLink.text)
		}
	})
	add("zoom-in", func() { w.activePane.Zoom(1) })
	add("zoom-out", func() { w.activePane.Zoom(-1) })
	add("zoom-normal", func() { w.activePane.Zoom(0) })
	add("next-session", func() { w.cycleSession(1) })
	add("prev-session", func() { w.cycleSession(-1) })
	add("next-pane", func() { w.cyclePane(1) })
	add("prev-pane", func() { w.cyclePane(-1) })
	add("rename-session", func() { w.RenameSession(w.sessionPane().SessionKey()) })
	add("kill-session", func() { w.KillSession(w.sessionPane().SessionKey()) })
	add("add-host", func() { w.AddHostDialog(LocalHost) })
	add("sidebar-other-side", func() { w.app.setSidebarRight(!w.app.sidebarRight) })
	add("fullscreen", w.toggleFullscreen)
	add("close-window", func() { w.window.Close() })
	for i := 1; i <= tabShortcuts; i++ {
		index := i - 1
		add("switch-to-"+strconv.Itoa(i), func() { w.tabs.selectAt(index) })
	}

	addStr("session-open", w.ShowSession)
	addStr("session-split-right", func(id string) { w.OpenInSplit(id, gtk.ORIENTATION_HORIZONTAL) })
	addStr("session-split-down", func(id string) { w.OpenInSplit(id, gtk.ORIENTATION_VERTICAL) })
	addStr("session-detach", w.DetachSession)
	addStr("session-rename", w.RenameSession)
	addStr("window-rename", w.RenameWindow)
	addStr("session-kill", w.KillSession)
	addStr("session-dismiss-attention", w.app.dismissAttention)
	add("dismiss-all-attention", w.app.dismissAllAttention)
	addStr("session-save-scrollback", func(key string) { w.SaveScrollback(key, false) })
	addStr("session-save-scrollback-as", func(key string) { w.SaveScrollback(key, true) })
	add("save-scrollback", func() { w.SaveScrollback(w.sessionPane().SessionKey(), false) })
	add("save-scrollback-as", func() { w.SaveScrollback(w.sessionPane().SessionKey(), true) })
	addStr("session-scrollback-dir", w.OpenScrollbackDir)
	add("scrollback-dir", func() { w.OpenScrollbackDir(w.sessionPane().SessionKey()) })
	addStr("host-new-session", func(host string) { w.NewSessionOn(w.activePane, host) })
	addStr("session-pin", func(key string) {
		if pin, ok := w.app.pinOf(key); ok {
			w.app.setPinned(pin, true)
		}
	})
	addStr("session-unpin", func(key string) {
		if pin, ok := w.app.pinOf(key); ok {
			w.app.setPinned(pin, false)
		}
	})
	addStr("pin-remove", func(key string) {
		if pin, ok := parsePinKey(key); ok {
			w.app.setPinned(pin, false)
		}
	})
	addStr("host-remove", w.confirmRemoveHost)
	addStr("host-key", w.checkHostKey)
	addStr("host-setup-key", w.setUpHostKey)
	addStr("host-claude-hooks", w.claudeHooksDialog)
	addStr("host-add-via", w.AddHostDialog)

	add("find-session", func() {
		w.setSidebarVisible(true)
		w.sidebar.FocusSearch()
	})

	group := glib.SimpleActionNewStateful("group-sessions", nil, glib.VariantFromBoolean(w.app.grouped))
	group.Connect("activate", func() { w.app.setGrouped(!w.app.grouped) })
	m.AddAction(group)
	w.groupAction = group

	showTabs := glib.SimpleActionNewStateful("show-tabs", nil, glib.VariantFromBoolean(w.app.showTabs))
	showTabs.Connect("activate", func() { w.app.setShowTabs(!w.app.showTabs) })
	m.AddAction(showTabs)
	w.tabsAction = showTabs

	showSidebar := glib.SimpleActionNewStateful("show-sidebar", nil, glib.VariantFromBoolean(true))
	showSidebar.Connect("activate", func() {
		w.setSidebarVisible(!showSidebar.GetState().GetBoolean())
	})
	m.AddAction(showSidebar)
	w.sidebarAction = showSidebar

	showShelf := glib.SimpleActionNewStateful("show-shelf", nil, glib.VariantFromBoolean(false))
	showShelf.Connect("activate", func() {
		show := !showShelf.GetState().GetBoolean()
		w.shelf.userShown, w.shelf.dismissed = show, !show
		w.setShelfVisible(show)
	})
	m.AddAction(showShelf)
	w.shelfAction = showShelf

	reattachAll := glib.SimpleActionNew("reattach-all", nil)
	reattachAll.Connect("activate", func() { w.app.reattachAll() })
	reattachAll.SetEnabled(false)
	m.AddAction(reattachAll)
	w.reattachAllAction = reattachAll
	w.shelf.installActions(m)
}

// setShelfVisible shows or hides the file shelf. Shown, it reads the window's sessions
// for files straight away.
func (w *Window) setShelfVisible(visible bool) {
	if w.shelfAction == nil {
		return
	}
	w.shelfAction.SetState(glib.VariantFromBoolean(visible))
	if visible == w.shelf.visible() {
		return
	}
	w.shelf.root.SetVisible(visible)
	if !visible {
		w.shelf.hover.hide()
	}
	if visible {
		w.scanShelfNow()
	}
}

// wantsShelfScan reports whether the window's panes are read for files for the shelf:
// while it's shown, or while it shows itself for new files.
func (w *Window) wantsShelfScan() bool {
	return w.shelf.visible() || w.app.shelfShow() == shelfShowNewFiles
}

// scanShelfNow reads the sessions of the window's panes for files for the shelf.
func (w *Window) scanShelfNow() {
	for _, p := range w.panes() {
		p.scanForShelf()
	}
}

// setSidebarVisible shows or hides the session list.
func (w *Window) setSidebarVisible(visible bool) {
	w.sidebarAction.SetState(glib.VariantFromBoolean(visible))
	w.sidebar.root.SetVisible(visible)
}

// syncGroupAction shows the application's grouping setting on the window's toggle.
func (w *Window) syncGroupAction() {
	w.groupAction.SetState(glib.VariantFromBoolean(w.app.grouped))
}

// placeTabs puts the tab bar above or below the panes, as the application is set to.
func (w *Window) placeTabs() {
	// Under the page strip, and above or below the pages.
	position := 1
	if w.app.tabsBottom {
		position = 2
	}
	w.content.ReorderChild(w.tabs.root, position)
	setClass(w.tabs.root, "ttt-tabbar-bottom", w.app.tabsBottom)
}

// syncTabsAction shows the application's tab bar setting on the window's toggle and bar.
func (w *Window) syncTabsAction() {
	w.tabsAction.SetState(glib.VariantFromBoolean(w.app.showTabs))
	w.tabs.syncVisible()
	for _, p := range w.allPanes() {
		p.tabs.syncVisible()
	}
}

// updateActionState enables the actions which make sense for the active pane.
func (w *Window) updateActionState() {
	p := w.activePane
	w.actions["copy"].SetEnabled(p.hasSelection())
	w.actions["paste"].SetEnabled(p.running)
	w.actions["open-link"].SetEnabled(w.contextLink.uri != "")
	w.actions["open-link-local"].SetEnabled(w.contextLink.host != LocalHost && w.contextLink.localURI != "")
	w.actions["download-link-remote"].SetEnabled(w.contextLink.remoteFile != "")
	w.actions["preview-link"].SetEnabled(w.contextLink.file != "" && previewable(w.contextLink.file))
	w.actions["preview-link-window"].SetEnabled(w.contextLink.file != "" && previewable(w.contextLink.file))
	w.actions["download-link"].SetEnabled(w.contextLink.downloadable())
	w.actions["download-link-as"].SetEnabled(w.contextLink.downloadable())
	w.actions["copy-link"].SetEnabled(w.contextLink.text != "")
	_, s := w.app.lookup(w.sessionPane().SessionKey())
	hasSession := s != nil
	w.actions["rename-session"].SetEnabled(hasSession)
	w.actions["close-page"].SetEnabled(len(w.pages) > 1)
	w.actions["next-page"].SetEnabled(len(w.pages) > 1)
	w.actions["prev-page"].SetEnabled(len(w.pages) > 1)
	w.actions["kill-session"].SetEnabled(hasSession)
	w.actions["save-scrollback"].SetEnabled(hasSession)
	w.actions["save-scrollback-as"].SetEnabled(hasSession)
}

// panes returns the window's panes.
func (w *Window) panes() []*Pane {
	return w.layout.Panes()
}

// setActivePane records which pane has focus.
func (w *Window) setActivePane(p *Pane) {
	if w.activePane == p {
		return
	}
	w.activePane = p
	if p.file == nil {
		w.terminalPane = p
	}
	w.refresh()
}

// ShowSession shows a session in the active pane, or while a preview is active, in the
// terminal pane whose session the window shows.
func (w *Window) ShowSession(id string) {
	if !w.showsSession(id) {
		// On another page, and not this one: go there.
		if pg, shown := w.pageShowing(id); pg != nil {
			w.showPage(pg)
			shown.Focus()
			return
		}
	}
	p := w.sessionPane()
	p.Show(id)
	p.Focus()
}

// sessionPane is the pane whose session the window's title and tab bar show: the active
// pane, unless it's a preview.
func (w *Window) sessionPane() *Pane {
	if p := w.activePane; p.file != nil && w.terminalPane != nil && !w.terminalPane.closed {
		return w.terminalPane
	}
	return w.activePane
}

// OpenInSplit opens a session in a new pane next to the active one.
func (w *Window) OpenInSplit(id string, orientation gtk.Orientation) {
	p := w.split(orientation)
	p.Show(id)
	p.Focus()
}

// SplitActive splits the active pane. The new pane starts empty, ready for a session to
// be picked from the list or created.
func (w *Window) SplitActive(orientation gtk.Orientation) {
	p := w.split(orientation)
	p.showEmpty("Empty pane", "Choose a session from the list, or start a new one.", false)
	p.Focus()
}

// openLinkDefault opens a link the way a double click does: a markdown file or image in
// the preview pane, a file on another host by downloading it, and anything else as Open
// Link does.
func (w *Window) openLinkDefault(l link) {
	switch {
	case l.file != "" && previewable(l.file):
		w.previewFile(l.host, l.file)
	case l.downloadable():
		w.downloadLink(l)
	case l.uri != "":
		w.openLinkFile(l)
	}
}

// remoteFallback reports whether a link opens a file on this machine which doesn't exist,
// named here, where the link is from another host, whose file it names may be there.
func remoteFallback(l link) (string, bool) {
	name, missing := missingFile(l.uri)
	return name, missing && l.remoteFile != "" && l.host != LocalHost
}

// openLinkFile opens a link's URI, as openLink does, unless it's a file on this machine
// which doesn't exist where the link is from another host which has the file it names:
// then it's that host's file, opened as openLinkDefault opens one.
func (w *Window) openLinkFile(l link) {
	name, tryRemote := remoteFallback(l)
	h := w.app.host(l.host)
	if !tryRemote || h == nil {
		w.openLink(l.uri)
		return
	}
	runAsync(w.app, func(ctx context.Context) (string, error) {
		return fileStamp(ctx, h, l.remoteFile)
	}, func(_ string, err error) {
		if err != nil {
			w.showError("Could not open the link",
				fmt.Sprintf("%s doesn't exist here, or on %s.", name, l.host))
			return
		}
		w.openLinkDefault(l.remoteLink())
	})
}

// previewFile shows a file from a host in the window's preview pane, or in a new one to
// the right of the active pane. The keyboard focus stays where it is.
func (w *Window) previewFile(host, name string) {
	if name == "" || w.app.host(host) == nil {
		return
	}
	target := w.previewPane
	if target == nil || target.file == nil || target.closed {
		target = nil
		for _, p := range w.panes() {
			if p.file != nil {
				target = p
			}
		}
	}
	active := w.activePane
	if target == nil {
		target = newPane(w)
		w.layout.Split(active, target, gtk.ORIENTATION_HORIZONTAL, false)
	}
	w.previewPane = target
	target.showFile(host, name)
	active.Focus()
	w.refresh()
}

func (w *Window) split(orientation gtk.Orientation) *Pane {
	w.recordLayout()
	p := newPane(w)
	w.layout.Split(w.activePane, p, orientation, false)
	w.refresh()
	return p
}

// dropSession handles a session dropped on a pane: the center shows it there, and an
// edge splits the pane and shows it on that side.
func (w *Window) dropSession(target *Pane, key string, zone dropZone) {
	if zone == zoneCenter {
		target.Show(key)
		target.Focus()
		return
	}
	orientation, before := zone.split()
	w.recordLayout()
	p := newPane(w)
	w.layout.Split(target, p, orientation, before)
	p.Show(key)
	p.Focus()
	w.refresh()
}

// placeSidebar puts the session list on the side the application says, keeping its width.
func (w *Window) placeSidebar() {
	width := w.sidebar.root.GetAllocatedWidth()
	if width <= 1 {
		width = w.app.cfg.Appearance.SidebarWidth
	}
	total := w.outer.GetAllocatedWidth()
	if total <= 1 {
		total, _ = w.window.GetSize()
	}
	if parent, err := w.sidebar.root.GetParent(); err == nil && parent != nil {
		w.outer.Remove(w.sidebar.root)
		w.outer.Remove(w.inner)
	}
	if parent, err := w.shelf.root.GetParent(); err == nil && parent != nil {
		w.inner.Remove(w.shelf.root)
		w.inner.Remove(w.main)
	}
	// The shelf is on the other side from the session list.
	if w.app.sidebarRight {
		w.inner.Pack1(w.shelf.root, false, false)
		w.inner.Pack2(w.main, true, false)
		w.outer.Pack1(w.inner, true, false)
		w.outer.Pack2(w.sidebar.root, false, false)
		w.outer.SetPosition(total - width)
	} else {
		w.inner.Pack1(w.main, true, false)
		w.inner.Pack2(w.shelf.root, false, false)
		w.outer.Pack1(w.sidebar.root, false, false)
		w.outer.Pack2(w.inner, true, false)
		w.outer.SetPosition(width)
	}
}

// closePaneAsked closes a pane, as asked from its button, menu or shortcut, so it can be
// undone.
func (w *Window) closePaneAsked(p *Pane) {
	if len(w.pages) > 1 || len(w.panes()) > 1 {
		w.recordLayout()
	}
	w.ClosePane(p)
}

// closePageAsked closes a page, as asked from its menu or shortcut, so it can be undone.
func (w *Window) closePageAsked(pg *page) {
	if pg != nil && len(w.pages) > 1 {
		w.recordLayout()
	}
	w.closePage(pg)
}

// ClosePane closes a pane. Its session keeps running. Closing the last pane closes the
// window.
func (w *Window) ClosePane(p *Pane) {
	pg := w.pageOf(p)
	if pg == nil {
		return
	}
	sibling := pg.layout.Remove(p)
	if sibling == nil {
		// The page's last pane: the page closes with it, or the window with its last page.
		if len(w.pages) > 1 {
			w.closePage(pg)
		} else {
			w.window.Close()
		}
		return
	}
	p.close()
	if pg != w.page {
		// On a page not shown, as when its session ends.
		for _, kept := range []**Pane{&pg.active, &pg.terminal, &pg.preview} {
			if *kept == p {
				*kept = nil
			}
		}
		if pg.active == nil {
			pg.active = sibling.firstLeaf()
		}
		if pg.terminal == nil {
			pg.terminal = pg.active
		}
		w.refresh()
		return
	}
	if w.activePane == p {
		w.activePane = sibling.firstLeaf()
	}
	w.activePane.Focus()
	w.refresh()
}

// MovePaneToNewWindow moves a pane of a split window to a window of its own, where it is
// on the screen and as big: a file preview with the same file, or the same session. The
// new window's session list is hidden, as for a session dragged out of a window.
func (w *Window) MovePaneToNewWindow(p *Pane) {
	if p.closed || len(w.panes()) < 2 || (p.file == nil && !p.running) {
		return
	}
	wx, wy := w.window.GetPosition()
	px, py, _ := p.root.TranslateCoordinates(w.window, 0, 0)
	width, height := p.root.GetAllocatedWidth(), p.root.GetAllocatedHeight()

	file, key := p.file, p.SessionKey()
	// Closed first, so a session isn't shown twice at once.
	w.ClosePane(p)

	nw := w.app.addWindow()
	nw.setSidebarVisible(false)
	moved := nw.activePane
	if file != nil {
		moved.showFile(file.host, file.file)
		moved.file.history = slices.Clone(file.history)
		moved.file.back.SetSensitive(len(file.history) > 0)
		nw.previewPane = moved
	} else {
		moved.Show(key)
	}
	nw.refresh()
	nw.window.Resize(max(width, minMovedWidth), max(height, minMovedHeight))
	nw.window.Move(wx+px, wy+py)
	nw.window.Present()
	moved.Focus()
}

// showsSession reports whether a session, by key, is in one of the window's panes.
func (w *Window) showsSession(key string) bool {
	for _, p := range w.panes() {
		if p.running && p.SessionKey() == key {
			return true
		}
	}
	return false
}

// DetachSession detaches the window's panes showing a session, by key. The session keeps
// running, and the panes show the page for a detached session, as when it's detached
// from elsewhere.
func (w *Window) DetachSession(key string) {
	for _, p := range w.allPanes() {
		if p.running && p.SessionKey() == key {
			p.detach()
		}
	}
}

// paneExited handles a pane whose tmux client stopped.
func (w *Window) paneExited(p *Pane, exitErr error) {
	key := p.SessionKey()
	hostName, id := splitKey(key)
	// Its name, while it's still known: the server may have gone with it.
	lostName := p.knownName
	if _, s := w.app.lookup(key); s != nil {
		lostName = s.Name
	}
	h := w.app.host(hostName)
	if h == nil {
		p.showEmpty("Host removed", "The host of this session is no longer listed.", false)
		w.refresh()
		return
	}
	if h.adopting.Load() {
		p.waitForAdoption(h, id, lostName)
		return
	}
	// Read the sessions now: the last poll may not know a session made since. A client
	// that failed may have because adopt-server is switching the server, which is then
	// left alone.
	runAsync(w.app, func(ctx context.Context) (*tmux.Snapshot, error) {
		if exitErr != nil && w.app.adoptionUnderway(ctx, h, true) {
			return nil, errAdopting
		}
		return h.client.Snapshot(ctx)
	}, func(snap *tmux.Snapshot, err error) {
		if p.closed || p.running {
			return
		}
		if errors.Is(err, errAdopting) {
			p.waitForAdoption(h, id, lostName)
			return
		}
		if err != nil {
			w.app.log.Warn("Could not read tmux sessions", zap.String("host", h.Name), zap.Error(err))
		}
		w.app.applySnapshot(h, snap, err)

		_, s := w.app.lookup(key)
		switch {
		case s != nil && exitErr != nil && w.app.resumable[h.Name].wasActive() && p.mayReattachItself():
			// The resumable server ended under the client, and is back already, with
			// the session: it's taken up again.
			p.attach(key)
		case s != nil:
			// The client detached, but the session is still there.
			p.showEmpty("Detached", fmt.Sprintf("The session “%s” is still running.", w.app.sessionName(key)), true)
		case err != nil && lostName != "":
			// The host can't be reached: the pane keeps its place, and its session's, which
			// it returns to once the host is back.
			p.lost = lostSession{host: h.Name, id: id, name: lostName}
			p.showLost(false)
		case err != nil:
			p.showEmpty("Disconnected", fmt.Sprintf("Could not reach %s: %v", h.Name, err), true)
		case serverLost(snap, exitErr) && lostName != "":
			// The server ended under the client, as in a crash, not as when its last
			// session ended: the pane keeps its place, for the session once it's back.
			p.loseSession(lostSession{host: h.Name, id: id, name: lostName})
			w.app.recoverServer(h)
		case w.pageOf(p) != nil && len(w.pageOf(p).layout.Panes()) > 1:
			w.ClosePane(p)
			return
		default:
			// The session ended. Move on to another one, as tmux does with detach-on-destroy off.
			if next := w.app.pickSession(w.app.visibleSessions()); next != "" && next != key {
				p.attach(next)
			} else {
				p.showEmpty("No sessions", "There are no tmux sessions running.", false)
			}
		}
		w.refresh()
	})
}

// newSessionDir returns the directory for a new session on a host: that of the active
// pane's session if it's on the same host, so a new session opens where the user is
// working. Remote sessions otherwise start in the remote home directory.
func (w *Window) newSessionDir(hostName string) string {
	if p := w.activePane; p.hostName == hostName {
		if _, s := w.app.lookup(p.SessionKey()); s != nil {
			if aw := s.ActiveWindow(); aw != nil && aw.Path != "" {
				return aw.Path
			}
		}
	}
	if hostName != LocalHost {
		return ""
	}
	if dir := w.app.cfg.Behaviour.NewSessionDirectory; dir != "" {
		return os.ExpandEnv(dir)
	}
	home, _ := os.UserHomeDir()
	return home
}

// NewSession creates a session and shows it in a pane. It goes on the host of the
// session the pane last showed, or this machine.
func (w *Window) NewSession(p *Pane) {
	hostName := p.hostName
	if hostName == "" || w.app.host(hostName) == nil {
		hostName = LocalHost
	}
	w.NewSessionOn(p, hostName)
}

// hostChooserHeight is the most the host chooser grows before it scrolls.
const hostChooserHeight = 320

// PromptNewSession creates a session for a pane. With one host it goes straight there;
// with several, a menu by anchor asks which, starting at the pane's host. A nil anchor
// points the menu at the pane.
func (w *Window) PromptNewSession(p *Pane, anchor gtk.IWidget) {
	if len(w.app.hosts) <= 1 {
		w.NewSession(p)
		return
	}
	if anchor == nil {
		anchor = p.root
	}
	popover, err := gtk.PopoverNew(anchor)
	if err != nil {
		return
	}
	addClass(popover, "ttt-host-chooser")

	title, _ := gtk.LabelNew("New Session On")
	title.SetXAlign(0)
	addClass(title, "ttt-group-header")
	addClass(title, "dim-label")

	list, _ := gtk.ListBoxNew()
	list.SetSelectionMode(gtk.SELECTION_BROWSE)
	list.SetActivateOnSingleClick(true)
	names := []string{}
	for _, h := range w.app.hosts {
		row, _ := gtk.ListBoxRowNew()
		box, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, rowSpacing)
		iconName := firstIcon("network-server-symbolic", "computer-symbolic")
		if h.Local() {
			iconName = firstIcon("computer-symbolic", "user-home-symbolic")
		}
		icon, _ := gtk.ImageNewFromIconName(iconName, gtk.ICON_SIZE_MENU)
		label, _ := gtk.LabelNew(h.Name)
		label.SetXAlign(0)
		box.PackStart(icon, false, false, 0)
		box.PackStart(label, true, true, 0)
		if h.err != nil {
			status, _ := gtk.LabelNew("unreachable")
			addClass(status, "dim-label")
			box.PackStart(status, false, false, 0)
			row.SetSensitive(false)
		}
		box.SetMarginStart(6)  //nolint:mnd // row padding
		box.SetMarginEnd(6)    //nolint:mnd
		box.SetMarginTop(4)    //nolint:mnd
		box.SetMarginBottom(4) //nolint:mnd
		row.Add(box)
		list.Add(row)
		names = append(names, h.Name)
		if h.Name == p.hostName || (p.hostName == "" && h.Local()) {
			list.SelectRow(row)
		}
	}
	list.Connect("row-activated", func(_ interface{}, row *gtk.ListBoxRow) {
		popover.Popdown()
		if i := row.GetIndex(); i >= 0 && i < len(names) {
			w.NewSessionOn(p, names[i])
		}
	})

	scroller, _ := gtk.ScrolledWindowNew(nil, nil)
	scroller.SetPolicy(gtk.POLICY_NEVER, gtk.POLICY_AUTOMATIC)
	scroller.SetPropagateNaturalHeight(true)
	scroller.SetMaxContentHeight(hostChooserHeight)
	scroller.Add(list)

	box, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	box.PackStart(title, false, false, 0)
	box.PackStart(scroller, true, true, 0)
	box.SetMarginBottom(4) //nolint:mnd // popover padding
	popover.Add(box)
	popover.Connect("closed", func() { popover.Destroy() })
	box.ShowAll()
	popover.Popup()
	if row := list.GetSelectedRow(); row != nil {
		row.GrabFocus()
	}
}

// NewSessionOn creates a session on a host and shows it in a pane.
func (w *Window) NewSessionOn(p *Pane, hostName string) {
	w.NewNamedSession(p, hostName, "")
}

// NewNamedSession creates a session with a name on a host and shows it in a pane. An
// empty name lets tmux choose.
func (w *Window) NewNamedSession(p *Pane, hostName, name string) {
	h := w.app.host(hostName)
	if h == nil {
		return
	}
	dir := w.newSessionDir(hostName)
	runAsync(w.app, func(ctx context.Context) (string, error) {
		return h.client.NewSession(ctx, name, dir)
	}, func(id string, err error) {
		if err != nil {
			w.app.log.Error("Could not create tmux session", zap.String("host", hostName), zap.Error(err))
			w.showError("Could not create a tmux session on "+hostName, err.Error())
			return
		}
		if p.closed {
			return
		}
		p.Show(sessionKey(hostName, id))
		p.Focus()
		h.requestPoll()
	})
}

// cycleSession shows the next or previous session of the list in the active pane.
func (w *Window) cycleSession(delta int) {
	ids := w.sidebar.visibleIDs()
	if len(ids) == 0 {
		return
	}
	current := -1
	for i, id := range ids {
		if id == w.sessionPane().SessionKey() {
			current = i
		}
	}
	next := (current + delta + len(ids)) % len(ids)
	if current < 0 && delta < 0 {
		next = len(ids) - 1
	}
	w.ShowSession(ids[next])
}

// cyclePane moves focus to the next or previous pane.
func (w *Window) cyclePane(delta int) {
	panes := w.panes()
	for i, p := range panes {
		if p == w.activePane {
			panes[(i+delta+len(panes))%len(panes)].Focus()
			return
		}
	}
}

func (w *Window) toggleFullscreen() {
	if w.fullscreen {
		w.window.Unfullscreen()
	} else {
		w.window.Fullscreen()
	}
	w.fullscreen = !w.fullscreen
}

// syncReattachAll shows the Reattach All button while one of the window's panes offers
// to reattach its session.
func (w *Window) syncReattachAll() {
	if w.reattachAll == nil || w.reattachAllAction == nil {
		return
	}
	waiting := false
	for _, p := range w.allPanes() {
		waiting = waiting || p.awaitsReattach()
	}
	w.reattachAllAction.SetEnabled(waiting)
	w.reattachAll.SetVisible(waiting)
}

// refresh redraws the window from the application's current state.
func (w *Window) refresh() {
	panes := w.panes()
	defer w.syncReattachAll()
	split := len(panes) > 1

	shown, selected := w.shownSessions()
	w.sidebar.update(shown, selected)
	w.updatePageTabs()
	// Split, each pane shows its own session's windows instead. The window's bar keeps
	// following the focused pane, for Alt+number.
	w.tabs.update(selected)
	w.tabs.setWanted(!split)

	now := timeNow()
	highlight := w.app.attention().Highlight
	offered := reuse(&w.hooksOffered)
	warned := reuse(&w.resumableWarned)
	for _, p := range panes {
		name := "Empty"
		busy, asking := false, false
		switch {
		case p.file != nil:
			name = p.file.title()
		case p.lost.host != "" || p.want.host != "":
			host, session := p.lost.host, p.lost.name
			if host == "" {
				host, session = p.want.host, p.want.name
			}
			name = session
			if host != LocalHost {
				name += " (" + host + ")"
			}
		case p.running:
			if _, s := w.app.lookup(p.SessionKey()); s != nil {
				p.knownName = s.Name
			}
			name = w.app.sessionName(p.SessionKey())
			busy = w.app.tracker.State(p.SessionKey(), now).Active
			_, asking = w.app.attentionReason(p.SessionKey())
		}
		p.showAttention(asking && highlight)
		p.showHooksOffer(w.hooksOfferFor(p, offered))
		p.showResumableWarning(w.resumableWarningFor(p, warned))
		p.updateHeader(name, busy, split)
		session := ""
		if p.running && p.file == nil {
			session = p.SessionKey()
		}
		p.tabs.update(session)
		p.tabs.setWanted(split)
		p.updateScrollbar()
	}

	title, subtitle := version.Name, ""
	if h, s := w.app.lookup(selected); s != nil {
		title = s.Name
		subtitle = w.subtitleOf.get(h, s.ActiveWindow())
	}
	if p := w.activePane; selected == "" && p != nil && p.file != nil {
		title, subtitle = p.file.title(), p.file.path.GetLabel()
	}
	if len(w.pages) > 1 {
		// Which page is shown comes first.
		if subtitle == "" {
			subtitle = w.page.name
		} else {
			subtitle = w.page.name + " · " + subtitle
		}
	}
	if w.status != "" {
		subtitle = w.status
	}
	attention := w.app.attentionTitle()
	windowTitle, subtitle := withAttention(title, subtitle, attention)
	setClass(w.header, "ttt-attention-title", attention != "")
	w.header.SetTitle(title)
	w.header.SetSubtitle(subtitle)
	w.window.SetTitle(windowTitle)
	w.updateActionState()
	w.shelf.sync()
}

// withAttention adds what attentionTitle says, if anything, to a window's titles: it
// returns the title for the window, as taskbars and window lists show it, and the title
// bar's subtitle. The title keeps naming what the window shows, first, so windows can be
// told apart; how many sessions need attention follows it there, and leads the subtitle.
func withAttention(title, subtitle, attention string) (string, string) {
	if attention == "" {
		return title, subtitle
	}
	if subtitle == "" {
		return title + " · " + attention, attention
	}
	return title + " · " + attention, attention + " · " + subtitle
}

// shownSessions returns the sessions shown in the window's panes, and the one in the
// focused pane, or "". The map is good until the next call.
func (w *Window) shownSessions() (map[string]bool, string) {
	shown := reuse(&w.shown)
	for _, p := range w.panes() {
		if p.running {
			shown[p.SessionKey()] = true
		}
	}
	p := w.sessionPane()
	selected := ""
	if p.running {
		selected = p.SessionKey()
	}
	return shown, selected
}

// setStatus shows a message in the title bar until it's cleared with "".
func (w *Window) setStatus(msg string) {
	w.status = msg
	w.refresh()
}

// copyLinkText puts the text of a clicked link on the clipboard, and says so in the
// title bar.
func (w *Window) copyLinkText(text string) {
	clip, err := gtk.ClipboardGet(gdk.SELECTION_CLIPBOARD)
	if err != nil {
		w.app.log.Warn("Could not get the clipboard", zap.Error(err))
		return
	}
	clip.SetText(text)
	shown := []rune(text)
	if len(shown) > copiedMaxChars {
		shown = append(shown[:copiedMaxChars-1], '…')
	}
	w.flashStatus("Copied " + string(shown))
}

// copiedMaxChars is the most of a copied link's text the title bar shows.
const copiedMaxChars = 60

// windowSubtitle describes a tmux window for the title bar.
// windowSubtitleOf is what a window's subtitle was made from, and the subtitle, made
// again only when they change.
type windowSubtitleOf struct {
	set                     bool
	host                    string
	index                   int
	name, title             string
	remote, windowAvailable bool
	subtitle                string
}

// get returns the subtitle for a session's active window aw, or nil, on host h.
func (o *windowSubtitleOf) get(h *Host, aw *tmux.Window) string {
	now := windowSubtitleOf{set: true, host: h.Name, remote: !h.Local(), windowAvailable: aw != nil}
	if aw != nil {
		now.index, now.name, now.title = aw.Index, aw.Name, aw.Title
	}
	now.subtitle = o.subtitle
	if *o == now {
		return o.subtitle
	}
	now.subtitle = ""
	if aw != nil {
		now.subtitle = windowSubtitle(aw)
	}
	if now.remote {
		now.subtitle = h.Name + " · " + now.subtitle
	}
	*o = now
	return now.subtitle
}

func windowSubtitle(aw *tmux.Window) string {
	if aw.Title != "" {
		return fmt.Sprintf("%d: %s — %s", aw.Index, aw.Name, aw.Title)
	}
	return fmt.Sprintf("%d: %s", aw.Index, aw.Name)
}

// destroyed releases the window's panes when it closes.
func (w *Window) destroyed() {
	for _, p := range w.allPanes() {
		p.close()
	}
}

// RenameSession asks for a new name for a session, by key.
func (w *Window) RenameSession(key string) {
	h, sess := w.app.lookup(key)
	if sess == nil {
		return
	}
	id := sess.ID
	name, ok := w.askName("Rename Session", sess.Name)
	if !ok {
		return
	}
	runAsync(w.app, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, h.client.RenameSession(ctx, id, name)
	}, func(_ struct{}, err error) {
		if err != nil {
			w.showError("Could not rename the session", err.Error())
		}
		h.requestPoll()
	})
}

// RenameWindow renames a tmux window, by the key of its host and window ID, after asking
// for the name.
func (w *Window) RenameWindow(key string) {
	h, win := w.app.lookupWindow(key)
	if win == nil {
		return
	}
	id := win.ID
	name, ok := w.askName("Rename Window", win.Name)
	if !ok {
		return
	}
	runAsync(w.app, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, h.client.RenameWindow(ctx, id, name)
	}, func(_ struct{}, err error) {
		if err != nil {
			w.showError("Could not rename the window", err.Error())
		}
		h.requestPoll()
	})
}

// askName asks for a new name in a dialog titled title, starting from current. It
// returns false if the dialog is cancelled or the name left empty.
func (w *Window) askName(title, current string) (string, bool) {
	dlg, err := gtk.DialogNewWithButtons(title, w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT|
		gtk.DIALOG_USE_HEADER_BAR,
		[]interface{}{"_Cancel", gtk.RESPONSE_CANCEL},
		[]interface{}{"_Rename", gtk.RESPONSE_ACCEPT})
	if err != nil {
		return "", false
	}
	defer dlg.Destroy()
	dlg.SetDefaultResponse(gtk.RESPONSE_ACCEPT)
	if btn, err := dlg.GetWidgetForResponse(gtk.RESPONSE_ACCEPT); err == nil {
		addClass(btn.ToWidget(), "suggested-action")
	}

	entry, _ := gtk.EntryNew()
	entry.SetText(current)
	entry.SetActivatesDefault(true)
	content, _ := dlg.GetContentArea()
	content.PackStart(padded(entry), true, true, 0)
	dlg.ShowAll()

	if dlg.Run() != gtk.RESPONSE_ACCEPT {
		return "", false
	}
	name, _ := entry.GetText()
	return name, name != ""
}

// KillSession destroys a session, by key, after confirming if configured to.
func (w *Window) KillSession(key string) {
	h, sess := w.app.lookup(key)
	if sess == nil {
		return
	}
	id := sess.ID
	if w.app.cfg.Behaviour.ConfirmKill {
		dlg := gtk.MessageDialogNew(w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT,
			gtk.MESSAGE_WARNING, gtk.BUTTONS_NONE, "Kill session “%s”?", w.app.sessionName(key))
		dlg.FormatSecondaryText("All programs running in the session will be terminated.")
		_, _ = dlg.AddButton("_Cancel", gtk.RESPONSE_CANCEL)
		killBtn, _ := dlg.AddButton("_Kill Session", gtk.RESPONSE_ACCEPT)
		addClass(killBtn, "destructive-action")
		dlg.SetDefaultResponse(gtk.RESPONSE_CANCEL)
		response := dlg.Run()
		dlg.Destroy()
		if response != gtk.RESPONSE_ACCEPT {
			return
		}
	}
	runAsync(w.app, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, h.client.KillSession(ctx, id)
	}, func(_ struct{}, err error) {
		if err != nil {
			w.showError("Could not kill the session", err.Error())
		}
		h.requestPoll()
	})
}

// sshHostListHeight is the most the ssh config host list grows before it scrolls.
const sshHostListHeight = 260

// originLabel is how an origin host is shown in the Add Host dialog.
func originLabel(name string) string {
	if name == LocalHost {
		return "This computer"
	}
	return name
}

// AddHostDialog asks for a host to list sessions from: typed in, or picked from the
// concrete hosts of the origin's ~/.ssh/config. The host is reached through the origin,
// which starts as origin: LocalHost for this machine, or any listed remote host.
func (w *Window) AddHostDialog(origin string) {
	if w.app.host(origin) == nil {
		origin = LocalHost
	}
	dlg, err := gtk.DialogNewWithButtons("Add Host", w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT|
		gtk.DIALOG_USE_HEADER_BAR,
		[]interface{}{"_Cancel", gtk.RESPONSE_CANCEL},
		[]interface{}{"_Add", gtk.RESPONSE_ACCEPT})
	if err != nil {
		return
	}
	defer dlg.Destroy()
	dlg.SetDefaultResponse(gtk.RESPONSE_ACCEPT)
	if btn, err := dlg.GetWidgetForResponse(gtk.RESPONSE_ACCEPT); err == nil {
		addClass(btn.ToWidget(), "suggested-action")
	}

	box, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, paneSpacing)

	// The origin: a dropdown of this machine and the listed remote hosts, which can be
	// searched by typing.
	originBox, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, paneSpacing)
	originTitle, _ := gtk.LabelNew("Origin")
	addClass(originTitle, "dim-label")
	originCombo, _ := gtk.ComboBoxTextNewWithEntry()
	originCombo.SetHExpand(true)
	byLabel := map[string]string{}
	completions, _ := gtk.ListStoreNew(glib.TYPE_STRING)
	for _, h := range w.app.hosts {
		label := originLabel(h.Name)
		originCombo.Append(h.Name, label)
		byLabel[strings.ToLower(label)] = h.Name
		_ = completions.SetValue(completions.Append(), 0, label)
	}
	originEntry, _ := originCombo.GetEntry()
	completion, _ := gtk.EntryCompletionNew()
	completion.SetModel(completions)
	completion.SetTextColumn(0)
	completion.SetInlineCompletion(true)
	completion.SetPopupCompletion(true)
	originEntry.SetCompletion(completion)
	originBox.PackStart(originTitle, false, false, 0)
	originBox.PackStart(originCombo, true, true, 0)
	box.PackStart(originBox, false, false, 0)

	entry, _ := gtk.EntryNew()
	entry.SetPlaceholderText("user@example.com")
	entry.SetActivatesDefault(true)
	entry.SetWidthChars(36) //nolint:mnd // room for a typical user@host
	hint, _ := gtk.LabelNew("An ssh destination or ssh config alias, as the origin knows it. ssh " +
		"runs on the origin, with its configuration and keys. The host needs tmux installed. From " +
		"this computer, ssh asks for a key's passphrase if it needs one; from another origin, the " +
		"host needs key or agent authentication.")
	hint.SetLineWrap(true)
	hint.SetMaxWidthChars(48) //nolint:mnd // dialog width
	hint.SetXAlign(0)
	addClass(hint, "dim-label")
	box.PackStart(entry, false, false, 0)
	box.PackStart(hint, false, false, 0)
	forward, _ := gtk.CheckButtonNewWithLabel("Forward my ssh agent through the origin")
	forward.SetTooltipText("Lets ssh on the origin use your keys, for when it has none of its own for " +
		"the host. Anyone with root on the origin can use them while you're connected.")
	box.PackStart(forward, false, false, 0)

	// The origin's ssh config hosts, filtered by what's typed.
	heading, _ := gtk.LabelNew("")
	heading.SetXAlign(0)
	addClass(heading, "ttt-group-header")
	addClass(heading, "dim-label")
	status, _ := gtk.LabelNew("")
	status.SetLineWrap(true)
	status.SetXAlign(0)
	addClass(status, "dim-label")
	holder, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	scroller, _ := gtk.ScrolledWindowNew(nil, nil)
	scroller.SetPolicy(gtk.POLICY_NEVER, gtk.POLICY_AUTOMATIC)
	scroller.SetShadowType(gtk.SHADOW_IN)
	scroller.SetPropagateNaturalHeight(true)
	scroller.SetMaxContentHeight(sshHostListHeight)
	scroller.Add(holder)
	box.PackStart(heading, false, false, 0)
	box.PackStart(status, false, false, 0)
	box.PackStart(scroller, true, true, 0)

	var list *gtk.ListBox
	filling := false
	showHosts := func(origin string, hosts []sshconfig.Host) {
		if list != nil {
			holder.Remove(list)
		}
		list, _ = gtk.ListBoxNew()
		list.SetSelectionMode(gtk.SELECTION_SINGLE)
		list.SetActivateOnSingleClick(false)
		aliases := make([]string, 0, len(hosts))
		for _, h := range hosts {
			name := h.Alias
			if origin != LocalHost {
				name += " via " + origin
			}
			list.Add(sshHostRow(h, w.app.host(name) != nil))
			aliases = append(aliases, h.Alias)
		}
		alias := func(row *gtk.ListBoxRow) string {
			if i := row.GetIndex(); i >= 0 && i < len(aliases) {
				return aliases[i]
			}
			return ""
		}
		// A click fills in the entry; a double click or Enter adds the host.
		list.Connect("row-selected", func(_ interface{}, row *gtk.ListBoxRow) {
			if row != nil && row.Object != nil {
				filling = true
				entry.SetText(alias(row))
				filling = false
			}
		})
		list.Connect("row-activated", func(_ interface{}, row *gtk.ListBoxRow) {
			entry.SetText(alias(row))
			dlg.Response(gtk.RESPONSE_ACCEPT)
		})
		list.SetFilterFunc(func(row *gtk.ListBoxRow) bool {
			text, _ := entry.GetText()
			h := hosts[row.GetIndex()]
			text = strings.ToLower(strings.TrimSpace(text))
			return filling || text == "" || strings.Contains(strings.ToLower(h.Alias+" "+h.HostName+" "+h.User), text)
		})
		holder.PackStart(list, true, true, 0)
		list.ShowAll()
		scroller.SetVisible(len(hosts) > 0)
		status.SetVisible(len(hosts) == 0)
		status.SetText("No hosts in its ssh configuration.")
	}
	entry.Connect("changed", func() {
		if !filling && list != nil {
			list.InvalidateFilter()
		}
	})

	// Loading the list: straight away for this machine, over ssh for a remote origin.
	// generation discards a load which finishes after the origin changed again.
	current, generation := "", 0
	load := func(origin string) {
		current = origin
		generation++
		gen := generation
		file := "~/.ssh/config"
		if origin == LocalHost {
			// The file Preferences chose, which this machine's ssh connects with.
			file = tildePath(w.app.sshHostsFile())
		}
		heading.SetText("From " + file + " on " + strings.ToLower(originLabel(origin)[:1]) + originLabel(origin)[1:])
		if origin == LocalHost {
			hosts, err := sshconfig.LoadUser(w.app.sshHostsFile())
			if err != nil {
				w.app.log.Warn("Could not read the ssh configuration", zap.Error(err))
			}
			showHosts(origin, hosts)
			return
		}
		h := w.app.host(origin)
		if h == nil {
			return
		}
		showHosts(origin, nil)
		status.SetText("Reading ~/.ssh/config from " + origin + "…")
		runAsync(w.app, func(ctx context.Context) ([]sshconfig.Host, error) {
			return loadRemoteSSHConfig(ctx, h.client.SSH)
		}, func(hosts []sshconfig.Host, err error) {
			if gen != generation {
				return
			}
			if err != nil {
				showHosts(origin, nil)
				status.SetText("Could not read ~/.ssh/config from " + origin + ": " + err.Error())
				return
			}
			showHosts(origin, hosts)
		})
	}
	originCombo.Connect("changed", func() {
		id := originCombo.GetActiveID()
		if id == "" {
			// Typed rather than picked: accept it once it names an origin.
			text, _ := originEntry.GetText()
			id = byLabel[strings.ToLower(strings.TrimSpace(text))]
		}
		dlg.SetResponseSensitive(gtk.RESPONSE_ACCEPT, id != "")
		forward.SetSensitive(id != "" && id != LocalHost)
		setClass(originEntry, "error", id == "")
		if id != "" && id != current {
			load(id)
		}
	})
	// What was last given, if the host couldn't be added, to try again with a change.
	if d := w.app.addHostDraft; d != nil {
		entry.SetText(d.destination)
		forward.SetActive(d.forwardAgent)
		if origin == LocalHost && w.app.host(d.origin) != nil {
			origin = d.origin
		}
	}
	originCombo.SetActiveID(origin)

	content, _ := dlg.GetContentArea()
	content.PackStart(padded(box), true, true, 0)
	dlg.ShowAll()
	load(origin)
	// Once the dialog is up: it focuses the origin otherwise, its first field.
	glib.IdleAdd(func() { entry.GrabFocus() })

	if dlg.Run() != gtk.RESPONSE_ACCEPT || current == "" {
		return
	}
	destination, _ := entry.GetText()
	w.app.AddHost(destination, current, forward.GetActive(), w)
}

// confirmRemoveHost removes a host, after listing and confirming the hosts reached
// through it, which go too.
func (w *Window) confirmRemoveHost(name string) {
	dependents := w.app.dependents(name)
	if len(dependents) == 0 {
		w.app.RemoveHost(name)
		return
	}
	names := make([]string, 0, len(dependents))
	for _, d := range dependents {
		names = append(names, "• "+d.Name)
	}
	dlg := gtk.MessageDialogNew(w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT,
		gtk.MESSAGE_WARNING, gtk.BUTTONS_NONE, "Remove %s and the hosts reached through it?", name)
	dlg.FormatSecondaryText("These hosts are reached through %s, so they will be removed too:\n\n%s\n\n"+
		"Panes showing their sessions keep running.", name, strings.Join(names, "\n"))
	_, _ = dlg.AddButton("_Cancel", gtk.RESPONSE_CANCEL)
	removeBtn, _ := dlg.AddButton(fmt.Sprintf("_Remove %d Hosts", len(dependents)+1), gtk.RESPONSE_ACCEPT)
	addClass(removeBtn, "destructive-action")
	dlg.SetDefaultResponse(gtk.RESPONSE_CANCEL)
	response := dlg.Run()
	dlg.Destroy()
	if response == gtk.RESPONSE_ACCEPT {
		w.app.RemoveHost(name)
	}
}

// sshHostRow is a host of the ssh configuration in the Add Host list.
func sshHostRow(h sshconfig.Host, added bool) *gtk.ListBoxRow {
	row, _ := gtk.ListBoxRowNew()
	box, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, rowSpacing)
	box.SetMarginStart(8)  //nolint:mnd // row padding
	box.SetMarginEnd(8)    //nolint:mnd
	box.SetMarginTop(4)    //nolint:mnd
	box.SetMarginBottom(4) //nolint:mnd

	text, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	name, _ := gtk.LabelNew(h.Alias)
	name.SetXAlign(0)
	text.PackStart(name, false, false, 0)
	detail := h.HostName
	if h.User != "" {
		detail = h.User + "@" + detail
		if h.HostName == "" {
			detail = h.User + "@" + h.Alias
		}
	}
	if detail != "" {
		sub, _ := gtk.LabelNew(detail)
		sub.SetXAlign(0)
		sub.SetEllipsize(pango.ELLIPSIZE_END)
		addClass(sub, "dim-label")
		addClass(sub, "ttt-session-subtitle")
		text.PackStart(sub, false, false, 0)
	}
	box.PackStart(text, true, true, 0)
	if added {
		mark, _ := gtk.LabelNew("added")
		addClass(mark, "dim-label")
		box.PackStart(mark, false, false, 0)
		row.SetSensitive(false)
	}
	row.Add(box)
	return row
}

// dialogPadding is the margin around dialog content.
const dialogPadding = 12

// padded gives a dialog's content its margin.
// tildePath shortens a path in the home directory to start with ~, as people write it.
func tildePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
		return "~/" + filepath.ToSlash(rel)
	}
	return p
}

func padded(widget gtk.IWidget) gtk.IWidget {
	box, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	box.SetMarginStart(dialogPadding)
	box.SetMarginEnd(dialogPadding)
	box.SetMarginTop(dialogPadding)
	box.SetMarginBottom(dialogPadding)
	box.PackStart(widget, true, true, 0)
	return box
}

// showError shows an error dialog.
func (w *Window) showError(primary, secondary string) {
	dlg := gtk.MessageDialogNew(w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT,
		gtk.MESSAGE_ERROR, gtk.BUTTONS_CLOSE, "%s", primary)
	dlg.FormatSecondaryText("%s", secondary)
	dlg.Run()
	dlg.Destroy()
}

// openLink opens a link's URI in the user's default application for it.
func (w *Window) openLink(uri string) {
	if uri == "" {
		return
	}
	if path, ok := missingFile(uri); ok {
		w.showError("Could not open the link", fmt.Sprintf("%s doesn't exist.", path))
		return
	}
	if err := gtkx.ShowURI(&w.window.Window, uri); err != nil {
		w.showError("Could not open the link", err.Error())
	}
}
