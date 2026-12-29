package ui

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/gotk3/gotk3/gdk"
	"github.com/gotk3/gotk3/glib"
	"github.com/gotk3/gotk3/gtk"
	"github.com/gotk3/gotk3/pango"
	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/agent"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/gtkx"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/vte"
)

// Stack pages of a pane.
const (
	pageTerminal = "terminal"
	pageEmpty    = "empty"
)

const (
	emptyIconSize = 64
	paneSpacing   = 6
	headerSpacing = 6
	// zoomStep is the font scale change of one zoom step, as in GNOME Terminal.
	zoomStep = 1.2
	minZoom  = 0.25
	maxZoom  = 4.0
)

// Pane is one terminal showing a tmux session through its own tmux client. It is a leaf
// of the window's split tree.
type Pane struct {
	win    *Window
	parent *split

	root        *gtk.Box
	header      *gtk.Box
	headerLabel *gtk.Label
	// attention is the header's chip saying the pane's session asks for attention, with
	// a button which dismisses the request, and asking whether it's shown.
	attention *gtk.Box
	asking    bool
	// hooksBar offers to set up Claude Code's hooks on hooksHost, while it's shown.
	hooksBar   *gtk.InfoBar
	hooksHost  string
	hooksLabel *gtk.Label
	// hooksSetUp is the bar's button that sets them up, or updates them.
	hooksSetUp *gtk.Button
	// resumableBar warns that resumableHost's tmux server doesn't survive a crash, while
	// it's shown.
	resumableBar     *gtk.InfoBar
	resumableHost    string
	resumableInstall *gtk.Button
	resumableLabel   *gtk.Label
	// lost is the session the pane waits for, as when its tmux server ended under it.
	lost lostSession
	// lostShown is what the pane said of its host, waiting for lost: a lostState.
	lostShown int
	// reattachedItself is when the pane last reattached by itself, after its resumable
	// server came back, so a client that keeps failing isn't started again and again.
	reattachedItself time.Time
	// want is the session a restored pane is to show once its host's sessions are known.
	want wantedSession
	// knownName is the name of the pane's session when last seen, for waiting for it
	// after its host can no longer say.
	knownName string
	headerDot *gtk.Label
	// moveOut moves the pane to a window of its own.
	moveOut *gtk.Button
	// tabs are the windows of the pane's session, under the header, shown while the
	// window is split.
	tabs  *tabBar
	stack *gtk.Stack
	term  *vte.Terminal
	// linkTags are the kinds of the terminal's link patterns, by tag.
	linkTags map[int]linkKind
	// hover previews the file of the link under the pointer, if there is one. hoverText
	// is the terminal's match under the pointer, and hoverSpan where tmux said the link
	// is. hoverSide is the side of its link the preview's shown on.
	hover     *hoverer
	hoverText string
	hoverSpan cellSpan
	hoverSide gtk.PositionType
	// shelfTimer waits to read the session for files for the shelf, while shelfWaiting
	// is set.
	shelfTimer   *time.Timer
	shelfWaiting bool
	// shelfScan reads the session for the shelf, once one has been asked for.
	shelfScan *shelfScanner
	// file shows a file in place of the terminal, when the pane is a preview, or is nil.
	file *filePreview
	// dropZone highlights where a dragged session would land.
	dropZone *gtk.Box
	// scrollbar shows where the view is in tmux's history, and scrolls it when dragged.
	scrollbar *gtk.Scrollbar
	scrollAdj *gtk.Adjustment

	emptyTitle  *gtk.Label
	emptyHint   *gtk.Label
	reattachBtn *gtk.Button
	// key is the key SessionKey last made, and the host and session it's of.
	key           struct{ host, id, key string }
	newSessionBtn *gtk.Button

	// hostName and sessionID are the session shown, or last shown.
	hostName  string
	sessionID string
	tty       string
	client    paneClient
	running   bool
	// generation increases with every client started, so the exit of a replaced client
	// is ignored.
	generation int
	closed     bool

	// clickCell is the cell a plain left button press was in, and clicking whether one is
	// down, so its release can tell a click on a link from a drag.
	clickCell [2]int
	clicking  bool
	// doubleClicks counts double clicks, so a click's copy, which waits to see whether
	// the click was the first of a double click, can tell that it was.
	doubleClicks int
	// dismissClick is set while the button that put away a hover preview is down, so
	// neither its press nor its release goes to the terminal.
	dismissClick bool

	// Mouse wheel state: lines waiting to be scrolled, whether a scroll command is
	// running, and the streak of quick wheel events which speeds scrolling up.
	scrollPending float64
	scrolling     bool
	scrollStreak  int
	lastScroll    time.Time
	lastScrollUp  time.Time
	// scrollState is the latest known position in tmux's history.
	scrollState tmux.ScrollState
	// scrollTarget is the position, in lines up from the bottom, the scrollbar was
	// dragged to and not yet scrolled to; hasTarget says if there is one.
	scrollTarget int
	hasTarget    bool
	// barHeld is set while the scrollbar is being dragged, so updates don't move it
	// under the pointer; settingBar while it's moved from tmux's state.
	barHeld    bool
	settingBar bool
}

func (p *Pane) widget() gtk.IWidget              { return p.root }
func (p *Pane) getParent() *split                { return p.parent }
func (p *Pane) setParent(s *split)               { p.parent = s }
func (p *Pane) appendLeaves(dst []*Pane) []*Pane { return append(dst, p) }
func (p *Pane) firstLeaf() *Pane                 { return p }

// SessionKey returns the key of the session the pane shows, or last showed, or "".
func (p *Pane) SessionKey() string {
	if p.sessionID == "" {
		return ""
	}
	// It's asked for many times a refresh: make it once for each session shown.
	if p.key.host != p.hostName || p.key.id != p.sessionID {
		p.key.host, p.key.id, p.key.key = p.hostName, p.sessionID, sessionKey(p.hostName, p.sessionID)
	}
	return p.key.key
}

// Running reports whether the pane's tmux client is running.
func (p *Pane) Running() bool { return p.running }

func newPane(w *Window) *Pane {
	p := &Pane{win: w}

	p.root, _ = gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	addClass(p.root, "ttt-pane")

	// The header names the session. It is only shown when the window is split.
	p.header, _ = gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, headerSpacing)
	addClass(p.header, "ttt-pane-header")
	p.headerDot, _ = gtk.LabelNew(dot)
	pulse(&p.headerDot.Widget)
	p.headerDot.SetNoShowAll(true)
	p.headerLabel, _ = gtk.LabelNew("")
	p.headerLabel.SetEllipsize(pango.ELLIPSIZE_END)
	p.headerLabel.SetHExpand(true)
	closeBtn, _ := gtk.ButtonNewFromIconName("window-close-symbolic", gtk.ICON_SIZE_MENU)
	closeBtn.SetRelief(gtk.RELIEF_NONE)
	closeBtn.SetFocusOnClick(false)
	closeBtn.SetTooltipText("Close Pane")
	closeBtn.Connect("clicked", func() { w.closePaneAsked(p) })
	p.moveOut, _ = gtk.ButtonNewFromIconName("window-new-symbolic", gtk.ICON_SIZE_MENU)
	p.moveOut.SetRelief(gtk.RELIEF_NONE)
	p.moveOut.SetFocusOnClick(false)
	p.moveOut.SetTooltipText("Move to New Window")
	p.moveOut.Connect("clicked", func() { glib.IdleAdd(func() { w.MovePaneToNewWindow(p) }) })
	p.attention, _ = gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, 0)
	addClass(p.attention, "ttt-attention-chip")
	chipLabel, _ := gtk.LabelNew("Needs attention")
	dismiss, _ := gtk.ButtonNewFromIconName("window-close-symbolic", gtk.ICON_SIZE_MENU)
	dismiss.SetRelief(gtk.RELIEF_NONE)
	dismiss.SetFocusOnClick(false)
	dismiss.SetTooltipText("Dismiss the Request for Attention")
	dismiss.Connect("clicked", func() {
		if p.running {
			w.app.dismissAttention(p.SessionKey())
		}
	})
	p.attention.PackStart(chipLabel, false, false, 0)
	p.attention.PackStart(dismiss, false, false, 0)
	p.attention.ShowAll()
	p.attention.SetNoShowAll(true)
	p.attention.Hide()
	p.header.PackStart(p.headerDot, false, false, 0)
	p.header.PackStart(p.headerLabel, true, true, 0)
	p.header.PackEnd(closeBtn, false, false, 0)
	p.header.PackEnd(p.moveOut, false, false, 0)
	p.header.PackEnd(p.attention, false, false, 0)
	// The header is hidden until the window splits. ShowAll skips it, so show its
	// children now.
	p.headerLabel.Show()
	closeBtn.Show()
	p.moveOut.SetNoShowAll(true)
	p.header.SetNoShowAll(true)

	// Clicking anywhere in the header focuses the pane.
	headerEvents, _ := gtk.EventBoxNew()
	headerEvents.Add(p.header)
	headerEvents.Connect("button-press-event", func() bool {
		p.Focus()
		return false
	})

	p.term = w.app.newTerminal()
	p.term.SetHExpand(true)
	p.term.SetVExpand(true)
	p.term.Connect("focus-in-event", func() bool {
		w.setActivePane(p)
		return false
	})
	p.term.OnContentsChanged(func() {
		w.app.requestPoll(p.hostName)
		p.queueShelfScan()
	})
	p.hover = newHoverer(w, p.term, func() gtk.PositionType { return p.hoverSide }, func() bool { return p.closed })
	p.hover.forgotten = func() { p.hoverText, p.hoverSpan = "", cellSpan{} }
	var err error
	if p.linkTags, err = addLinks(p.term); err != nil {
		w.app.log.Warn("Some links won't be recognised", zap.Error(err))
	}
	// Before VTE's own handler, which would otherwise give the click to tmux whenever its
	// mouse option is on, and tmux's menu can't paste the clipboard.
	p.term.Connect("button-press-event", func(_ interface{}, ev *gdk.Event) bool {
		// A click that puts away a preview being read does only that.
		if p.hover.engaged() || w.shelf.hover.engaged() {
			p.hidePreview()
			w.shelf.hover.hide()
			p.dismissClick = true
			return true
		}
		p.hidePreview()
		w.shelf.hover.hide()
		return p.onButtonPress(ev)
	})
	p.term.Connect("button-release-event", func(_ interface{}, ev *gdk.Event) bool {
		if p.dismissClick {
			p.dismissClick = false
			return true
		}
		p.onButtonRelease(ev)
		return false
	})
	p.term.Connect("motion-notify-event", func(_ interface{}, ev *gdk.Event) bool {
		p.onMotion(ev)
		return false
	})
	// Leaving the terminal may be for the preview, which is over it.
	p.term.Connect("leave-notify-event", func() bool {
		if p.hover.preview != nil {
			p.hover.hideSoon()
		} else {
			p.hidePreview()
		}
		return false
	})
	p.term.Connect("key-press-event", func() bool {
		p.hidePreview()
		w.shelf.hover.hide()
		return false
	})
	// Input the terminal sends its program, typed or pasted, takes back the session's
	// request for attention, if that's how requests are cleared. Shortcuts the
	// application takes, such as switching pages, aren't sent, so don't.
	p.term.OnCommit(func() {
		if p.running && p.file == nil {
			w.app.noteTyping(p.SessionKey())
		}
	})

	p.term.Connect("scroll-event", func(_ interface{}, ev *gdk.Event) bool {
		p.hidePreview()
		return p.onScroll(gdk.EventScrollNewFromEvent(ev))
	})

	p.stack, _ = gtk.StackNew()
	p.stack.AddNamed(p.term, pageTerminal)
	p.stack.AddNamed(p.buildEmptyPage(), pageEmpty)

	// Sessions dragged from the list drop on the pane, over the terminal.
	overlay, _ := gtk.OverlayNew()
	overlay.Add(p.stack)
	p.dropZone, _ = gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	addClass(p.dropZone, "ttt-drop-zone")
	p.dropZone.SetNoShowAll(true)
	overlay.AddOverlay(p.dropZone)
	overlay.SetOverlayPassThrough(p.dropZone, true)
	// So do files dragged from a file manager, which are uploaded to the pane's directory.
	overlay.DragDestSet(0, paneDropTargets(), dropAction)
	takesFiles := func(ctx interface{}) bool {
		return w.app.dragKey == "" && p.takesUploads() && gtkx.DragDestTarget(&overlay.Widget, ctx) == uriListTarget
	}
	overlay.Connect("drag-motion", func(_ interface{}, ctx interface{}, x, y int, time uint) bool {
		switch {
		case w.app.dragKey != "":
			p.showDropZone(zoneAt(x, y, overlay.GetAllocatedWidth(), overlay.GetAllocatedHeight()))
		case takesFiles(ctx):
			p.showDropZone(zoneCenter)
		default:
			gtkx.DragStatus(ctx, 0, time)
			return false
		}
		gtkx.DragStatus(ctx, dropAction, time)
		return true
	})
	overlay.Connect("drag-leave", func() { p.hideDropZone() })
	overlay.Connect("drag-drop", func(_ interface{}, ctx interface{}, x, y int, time uint) bool {
		if takesFiles(ctx) {
			// The files' names come in drag-data-received.
			gtkx.DragGetData(&overlay.Widget, ctx, uriListTarget, time)
			return true
		}
		key := w.app.dragKey
		zone := zoneAt(x, y, overlay.GetAllocatedWidth(), overlay.GetAllocatedHeight())
		gtkx.DragFinish(ctx, key != "", time)
		w.app.endDrag()
		if key != "" {
			// After the drag finishes, so the layout doesn't change under it.
			glib.IdleAdd(func() { w.dropSession(p, key, zone) })
		}
		return true
	})
	overlay.Connect("drag-data-received", func(_ interface{}, ctx interface{}, x, y int, data interface{},
		_ uint, time uint,
	) {
		var files []string
		if sel, ok := data.(*gtk.SelectionData); ok && sel != nil {
			// Not sel.GetURIs(), which crashes in gotk3.
			files = localFiles(parseURIList(sel.GetData()))
		}
		gtkx.DragFinish(ctx, len(files) > 0, time)
		p.hideDropZone()
		if len(files) > 0 {
			glib.IdleAdd(func() { p.uploadFiles(files, x, y) })
		}
	})

	// The scrollbar follows tmux's history rather than the terminal's, which tmux
	// redraws in place.
	p.scrollAdj, _ = gtk.AdjustmentNew(0, 0, 1, 1, 1, 1)
	p.scrollbar, _ = gtk.ScrollbarNew(gtk.ORIENTATION_VERTICAL, p.scrollAdj)
	p.scrollbar.SetNoShowAll(true)
	p.scrollAdj.Connect("value-changed", func() {
		if p.settingBar {
			return
		}
		p.scrollTarget = p.scrollState.History - int(p.scrollAdj.GetValue()+0.5) //nolint:mnd // round
		p.hasTarget = true
		p.flushScroll()
	})
	p.scrollbar.Connect("button-press-event", func() bool {
		p.barHeld = true
		return false
	})
	p.scrollbar.Connect("button-release-event", func() bool {
		p.barHeld = false
		return false
	})
	body, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, 0)
	body.PackStart(overlay, true, true, 0)
	body.PackStart(p.scrollbar, false, false, 0)

	p.tabs = newTabBar(w)
	addClass(p.tabs.root, "ttt-pane-tabbar")
	// A tab acts on this pane's session, so the pane takes the focus too.
	p.tabs.onClick = p.Focus
	p.hooksBar = newHooksBar(p)
	p.resumableBar = newResumableBar(p)
	p.root.PackStart(headerEvents, false, false, 0)
	p.root.PackStart(p.hooksBar, false, false, 0)
	p.root.PackStart(p.resumableBar, false, false, 0)
	p.root.PackStart(p.tabs.root, false, false, 0)
	p.root.PackStart(body, true, true, 0)
	p.root.ShowAll()
	p.showEmpty("No session", "Choose a session from the list, or start a new one.", false)
	return p
}

// buildEmptyPage builds the page shown when the pane has no tmux client.
func (p *Pane) buildEmptyPage() gtk.IWidget {
	box, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, paneSpacing)
	box.SetHAlign(gtk.ALIGN_CENTER)
	box.SetVAlign(gtk.ALIGN_CENTER)

	icon, _ := gtk.ImageNewFromIconName("utilities-terminal-symbolic", gtk.ICON_SIZE_DIALOG)
	icon.SetPixelSize(emptyIconSize)
	addClass(icon, "dim-label")
	p.emptyTitle, _ = gtk.LabelNew("")
	addClass(p.emptyTitle, "ttt-empty-title")
	p.emptyHint, _ = gtk.LabelNew("")
	addClass(p.emptyHint, "dim-label")
	p.emptyHint.SetLineWrap(true)
	p.emptyHint.SetJustify(gtk.JUSTIFY_CENTER)

	buttons, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, paneSpacing)
	buttons.SetHAlign(gtk.ALIGN_CENTER)
	p.reattachBtn, _ = gtk.ButtonNewWithLabel("Reattach")
	p.reattachBtn.Connect("clicked", p.reattach)
	p.reattachBtn.Connect("focus-in-event", func() bool {
		p.win.setActivePane(p)
		return false
	})
	p.newSessionBtn, _ = gtk.ButtonNewWithLabel("New Session")
	addClass(p.newSessionBtn, "suggested-action")
	p.newSessionBtn.Connect("clicked", func() { p.win.PromptNewSession(p, p.newSessionBtn) })
	p.newSessionBtn.Connect("focus-in-event", func() bool {
		p.win.setActivePane(p)
		return false
	})
	buttons.PackStart(p.reattachBtn, false, false, 0)
	buttons.PackStart(p.newSessionBtn, false, false, 0)
	p.reattachBtn.SetNoShowAll(true)

	box.PackStart(icon, false, false, 0)
	box.PackStart(p.emptyTitle, false, false, 0)
	box.PackStart(p.emptyHint, false, false, 0)
	box.PackStart(buttons, false, false, paneSpacing)

	// Clicking the page focuses the pane.
	events, _ := gtk.EventBoxNew()
	addClass(events, "ttt-empty")
	events.Add(box)
	events.Connect("button-press-event", func() bool {
		p.Focus()
		return false
	})
	return events
}

// showEmpty shows the empty page with a message.
func (p *Pane) showEmpty(title, hint string, reattach bool) {
	p.closeFile()
	p.emptyTitle.SetText(title)
	p.emptyHint.SetText(hint)
	p.reattachBtn.SetVisible(reattach)
	p.stack.SetVisibleChildName(pageEmpty)
	p.win.syncReattachAll()
}

// awaitsReattach reports whether the pane shows its Reattach button: its session was
// detached, couldn't be reached, or its client couldn't start.
func (p *Pane) awaitsReattach() bool {
	return !p.closed && !p.running && p.file == nil && p.reattachBtn.GetVisible()
}

// reattach attaches the pane to its session again, as its Reattach button does.
func (p *Pane) reattach() {
	if p.lost.host != "" {
		p.reattachLost()
		return
	}
	p.attach(p.SessionKey())
}

// showFile shows a file from a host in the pane, in place of the terminal. The pane
// mustn't have a tmux client running.
func (p *Pane) showFile(host, name string) {
	p.want, p.lost = wantedSession{}, lostSession{}
	if p.file == nil {
		p.file = newFilePreview(p)
		p.stack.AddNamed(p.file.root, pageFile)
	}
	p.stack.SetVisibleChildName(pageFile)
	p.file.open(host, name, false)
}

// closeFile stops showing a file, if the pane is.
func (p *Pane) closeFile() {
	if p.file == nil {
		return
	}
	p.file.stop()
	p.stack.Remove(p.file.root)
	p.file = nil
}

// copySelection copies what's selected in the pane.
func (p *Pane) copySelection() {
	if p.file != nil {
		p.file.copySelection()
	} else {
		p.term.CopyClipboard()
	}
}

// hasSelection reports whether anything's selected in the pane to copy.
func (p *Pane) hasSelection() bool {
	if p.file != nil {
		return p.file.hasSelection()
	}
	return p.running && p.term.HasSelection()
}

// Focus moves keyboard focus into the pane.
func (p *Pane) Focus() {
	switch {
	case p.file != nil:
		p.file.focus()
	case p.running:
		p.term.GrabFocus()
	default:
		p.newSessionBtn.GrabFocus()
	}
	p.win.setActivePane(p)
}

// Show makes the pane show a session, by key. A running local client is switched to it
// with switch-client, which keeps the terminal and is quicker than a new client. A remote
// one is replaced: its tty is on the other host. The ssh master connection makes that
// quick too.
func (p *Pane) Show(key string) {
	p.want, p.lost = wantedSession{}, lostSession{}
	p.hidePreview()
	hostName, id := splitKey(key)
	if p.running && p.SessionKey() == key {
		return
	}
	if p.running && p.tty != "" && hostName == LocalHost && p.hostName == LocalHost {
		h := p.win.app.host(LocalHost)
		tty := p.tty
		generation := p.generation
		runAsync(p.win.app, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, h.client.SwitchClient(ctx, tty, id)
		}, func(_ struct{}, err error) {
			if p.closed || generation != p.generation {
				return
			}
			if err != nil {
				p.win.app.log.Debug("switch-client failed: starting a new client", zap.Error(err))
				p.attach(key)
				return
			}
			p.sessionID = id
			p.win.app.tracker.MarkSeen(key)
			p.win.refresh()
		})
		return
	}
	p.attach(key)
}

// attach starts a tmux client for a session in the pane's terminal, replacing any
// running one.
func (p *Pane) attach(key string) {
	hostName, id := splitKey(key)
	h := p.win.app.host(hostName)
	if id == "" || h == nil || p.closed {
		return
	}
	if h.adopting.Load() {
		name := ""
		if _, s := p.win.app.lookup(key); s != nil {
			name = s.Name
		}
		p.waitForAdoption(h, id, name)
		return
	}
	p.lost = lostSession{}
	log := p.win.app.log.With(zap.String("host", hostName), zap.String("session", id))

	// The first client on a host waits for its tmux version, which says whether it can
	// pass hyperlinks on. Until a poll has reached the host, clients go without: a remote
	// one may need its interactive ssh to connect at all.
	if !h.featuresKnown && h.polled && h.err == nil {
		runAsync(p.win.app, h.client.ServerVersion, func(version string, err error) {
			if !h.featuresKnown {
				h.featuresKnown = true
				if err == nil {
					h.version = version
				}
				if err == nil && tmux.SupportsHyperlinks(version) {
					h.features = []string{"hyperlinks"}
				}
				log.Debug("tmux version", zap.String("version", version), zap.Error(err))
			}
			p.attach(key)
		})
		return
	}

	// Starting on a new pty closes the old one, which hangs up the old client.
	p.generation++
	generation := p.generation
	if h.client.Remote() && h.client.SSH.HasAgents() && vte.StartPtySupported {
		// The agent's terminal takes round trips to start, off the main loop.
		env := map[string]string{"TERM": terminalTerm, "COLORTERM": terminalColorTerm}
		runAsync(p.win.app, func(ctx context.Context) (*agent.Terminal, error) {
			return h.client.AttachThroughAgent(ctx, id, h.features, env)
		}, func(term *agent.Terminal, err error) {
			if p.closed || generation != p.generation {
				if term != nil {
					_ = term.Close()
				}
				return
			}
			switch {
			case err != nil:
				p.startFailed(log, err)
			case term == nil:
				// No agent for the host: its own ssh.
				p.startProcess(log, h, key, generation)
			default:
				p.startAgentTerminal(log, term, key, generation)
			}
		})
		return
	}
	p.startProcess(log, h, key, generation)
}

// paneClient is a pane's running tmux client: a process here, such as tmux or the ssh
// running it on another host, or a terminal on another host through its agent.
type paneClient interface {
	// Wait waits for the client to exit.
	Wait() error
	// Hangup hangs the client up, which tmux takes as it detaching.
	Hangup()
}

type processClient struct{ cmd *exec.Cmd }

func (c processClient) Wait() error { return c.cmd.Wait() }

func (c processClient) Hangup() {
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Signal(syscall.SIGHUP)
	}
}

type agentClient struct{ term *agent.Terminal }

func (c agentClient) Wait() error { return c.term.Wait() }
func (c agentClient) Hangup()     { _ = c.term.Close() }

// startProcess starts a tmux client for a session as a process on the pane's pty: tmux
// itself, or ssh running it on the session's host.
func (p *Pane) startProcess(log *zap.Logger, h *Host, key string, generation int) {
	_, id := splitKey(key)
	cmd := tmux.Command(context.Background(), h.client.AttachArgv(id, h.features...))
	cmd.Env = terminalEnv(os.Environ())
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	tty, err := p.term.Start(cmd)
	if err != nil {
		p.startFailed(log, err)
		return
	}
	log.Debug("Started tmux client", zap.String("tty", tty), zap.Int("pid", cmd.Process.Pid))
	p.started(processClient{cmd}, tty, key, generation)
}

// startAgentTerminal shows a tmux client started on another host through its agent.
func (p *Pane) startAgentTerminal(log *zap.Logger, term *agent.Terminal, key string, generation int) {
	tty, err := p.term.StartPty(term)
	if err != nil {
		_ = term.Close()
		p.startFailed(log, err)
		return
	}
	log.Debug("Started tmux client through the agent", zap.String("tty", tty))
	p.started(agentClient{term}, tty, key, generation)
}

// startFailed shows that a tmux client couldn't start.
func (p *Pane) startFailed(log *zap.Logger, err error) {
	log.Error("Could not start tmux client", zap.Error(err))
	p.running = false
	p.showEmpty("Could not start tmux", err.Error(), true)
}

// started shows a tmux client which has started, and waits for it to exit.
func (p *Pane) started(client paneClient, tty, key string, generation int) {
	hostName, id := splitKey(key)
	p.client, p.tty, p.hostName, p.sessionID, p.running = client, tty, hostName, id, true
	p.win.app.tracker.MarkSeen(key)
	p.closeFile()
	p.stack.SetVisibleChildName(pageTerminal)
	p.win.syncReattachAll()
	if p.win.activePane == p {
		p.term.GrabFocus()
	}

	go func() {
		err := client.Wait()
		glib.IdleAdd(func() { p.exited(generation, err) })
	}()
	p.win.refresh()
}

// exited handles the end of a tmux client.
func (p *Pane) exited(generation int, err error) {
	if p.closed || generation != p.generation {
		return
	}
	p.win.app.log.Debug("tmux client exited", zap.String("session", p.sessionID), zap.Error(err))
	p.running, p.tty, p.client = false, "", nil
	p.hidePreview()
	p.win.paneExited(p, err)
}

// terminalEnv returns the environment of a tmux client.
func terminalEnv(env []string) []string {
	result := make([]string, 0, len(env)+2) //nolint:mnd // the two variables added below
	for _, kv := range tmux.Environ(env) {
		if strings.HasPrefix(kv, "TERM=") || strings.HasPrefix(kv, "COLORTERM=") {
			continue
		}
		result = append(result, kv)
	}
	return append(result, "TERM="+terminalTerm, "COLORTERM="+terminalColorTerm)
}

// The terminal type of tmux clients.
const (
	terminalTerm      = "xterm-256color"
	terminalColorTerm = "truecolor"
)

// detach hangs up the pane's client, which tmux takes as the client detaching. Unlike
// close, the pane stays: it sees its client exit, and shows that the session was
// detached. A remote client is hung up with its ssh connection.
func (p *Pane) detach() {
	if p.running && p.client != nil {
		p.client.Hangup()
	}
}

// close hangs up the pane's client. The session keeps running.
func (p *Pane) close() {
	p.closed = true
	if p.shelfTimer != nil {
		p.shelfTimer.Stop()
	}
	p.shelfWaiting = false
	p.hidePreview()
	p.closeFile()
	if p.client != nil {
		p.client.Hangup()
	}
}

// syncSession follows a local client which changed session inside tmux. Remote clients'
// ttys are on the other host, so they can't be followed.
func (p *Pane) syncSession(snap *tmux.Snapshot) {
	if !p.running || p.tty == "" || p.hostName != LocalHost {
		return
	}
	if id := snap.ClientSession(p.tty); id != "" && id != p.sessionID {
		p.sessionID = id
	}
}

// showAttention marks the pane while its session asks for attention: an outline, and
// the header, shown even when the window isn't split, says so, with a button to dismiss
// the request.
func (p *Pane) showAttention(asking bool) {
	if asking == p.asking {
		return
	}
	p.asking = asking
	setClass(p.root, "ttt-attention", asking)
	p.attention.SetVisible(asking)
}

// updateHeader shows the session name and activity in the pane header. A pane whose
// session asks for attention shows it, split or not.
func (p *Pane) updateHeader(name string, busy bool, showHeader bool) {
	showHeader = showHeader || p.asking
	p.headerLabel.SetText(name)
	p.header.SetVisible(showHeader)
	// An empty pane has nothing to move.
	p.moveOut.SetVisible(p.file != nil || p.running)
	p.headerDot.SetVisible(busy && showHeader)
	setClass(p.root, "ttt-active", p.win.activePane == p)
}

// onButtonPress opens a link on Ctrl+click, or downloads the file a link on another
// host names, opens a link on a double click, and shows the context menu on a right click.
// A plain left click is noted for onButtonRelease, and left to the terminal.
// A program in the pane that has asked for mouse events, such as vim or htop, gets the
// right click instead, unless Shift is held, as in GNOME Terminal. tmux itself doesn't
// count: with its mouse option on, the menu still shows.
func (p *Pane) onButtonPress(event *gdk.Event) bool {
	ev := gdk.EventButtonNewFromEvent(event)
	p.clicking = false
	if ev.Type() == gdk.EVENT_2BUTTON_PRESS && ev.Button() == gdk.BUTTON_PRIMARY &&
		ev.State()&uint(clickModifiers) == 0 && !p.programWantsMouse() {
		p.doubleClicks++
		// On a link, the terminal doesn't select the word too.
		return p.withLinkAt(event, func(l link, ok bool) {
			if ok {
				p.win.openLinkDefault(l)
			}
		})
	}
	if ev.Type() != gdk.EVENT_BUTTON_PRESS {
		return false
	}
	if ev.Button() == gdk.BUTTON_PRIMARY && ev.State()&uint(clickModifiers) == 0 {
		col, row := p.term.CellAt(ev.X(), ev.Y())
		p.clickCell, p.clicking = [2]int{col, row}, true
		return false
	}
	if ev.Button() == gdk.BUTTON_PRIMARY && ev.State()&uint(gdk.CONTROL_MASK) != 0 {
		return p.withLinkAt(event, func(l link, ok bool) {
			switch {
			case !ok:
			case l.downloadable():
				p.win.downloadLink(l)
			default:
				p.win.openLinkFile(l)
			}
		})
	}
	if ev.Button() != gdk.BUTTON_SECONDARY {
		return false
	}
	if ev.State()&uint(gdk.SHIFT_MASK) == 0 && p.programWantsMouse() {
		return false
	}
	p.Focus()
	rect := gdk.Rectangle{}
	rect.SetX(int(ev.X()))
	rect.SetY(int(ev.Y()))
	rect.SetWidth(1)
	rect.SetHeight(1)
	show := func(l link, onLink bool) {
		p.win.contextLink = l
		p.win.updateActionState()
		popover, err := gtk.PopoverNewFromModel(p.term, terminalMenu(onLink))
		if err != nil {
			return
		}
		popover.SetPointingTo(rect)
		popover.SetPosition(gtk.POS_BOTTOM)
		popover.Popup()
	}
	if !p.withLinkAt(event, show) {
		show(link{}, false)
	}
	return true
}

// clickModifiers are the modifiers that make a left click something other than a plain
// click.
const clickModifiers = gdk.CONTROL_MASK | gdk.SHIFT_MASK | gdk.MOD1_MASK | gdk.SUPER_MASK

// onButtonRelease copies the text a link shows, rather than where it leads, when a plain
// left click, which didn't move or select anything, ends on one. It waits for the double
// click time first, and doesn't copy if the click was the first of a double click, which
// opens the link. A program in the pane that has asked for mouse events has the click
// instead.
func (p *Pane) onButtonRelease(event *gdk.Event) {
	ev := gdk.EventButtonNewFromEvent(event)
	if !p.clicking || ev.Button() != gdk.BUTTON_PRIMARY {
		return
	}
	p.clicking = false
	col, row := p.term.CellAt(ev.X(), ev.Y())
	if [2]int{col, row} != p.clickCell || p.term.HasSelection() || p.programWantsMouse() {
		return
	}
	clicks := p.doubleClicks
	copyText := func(text string) {
		glib.TimeoutAdd(doubleClickTime(), func() bool {
			if p.doubleClicks == clicks {
				p.win.copyLinkText(text)
			}
			return false
		})
	}
	// An OSC 8 hyperlink's text is in the terminal, which only gives its URI as a match.
	if m, ok := p.term.MatchAt(event); ok && m.Hyperlink {
		if text, ok := p.term.HyperlinkText(event); ok && strings.TrimSpace(text) != "" {
			copyText(text)
		}
		return
	}
	p.withLinkAt(event, func(l link, ok bool) {
		if ok && l.shown != "" {
			copyText(l.shown)
		}
	})
}

// doubleClickTime returns the longest time between the clicks of a double click, in
// milliseconds.
func doubleClickTime() uint {
	const fallback = 400
	settings, err := gtk.SettingsGetDefault()
	if err != nil {
		return fallback
	}
	v, err := settings.GetProperty("gtk-double-click-time")
	if ms, ok := v.(int); err == nil && ok && ms > 0 {
		return uint(ms)
	}
	return fallback
}

// linkResult is a link found in tmux's copy of a pane: its text, the kind of pattern it
// matched and the pane's directory. useVTE says to go by the terminal instead.
type linkResult struct {
	text   string
	kind   linkKind
	dir    string
	span   cellSpan
	found  bool
	useVTE bool
}

// withLinkAt finds the link under a mouse event, and calls then with it, or with ok
// false if there's none. It reports whether there may be one, and so whether then will be
// called: then is called later when tmux has to be asked.
//
// The terminal finds links in what it shows, and across the lines it wrapped. That
// covers a window of one pane as wide as the terminal, where tmux leaves wrapping to the
// terminal. Elsewhere tmux draws each row of a pane separately, so a link it wrapped looks
// like two lines: tmux's own copy of the pane's lines, with wrapped lines joined, is read
// instead.
func (p *Pane) withLinkAt(event *gdk.Event, then func(l link, ok bool)) bool {
	m, matched := p.term.MatchAt(event)
	ev := gdk.EventButtonNewFromEvent(event)
	return p.linkAt(m, matched, ev.X(), ev.Y(), then)
}

// linkAt is withLinkAt for the point x, y of the terminal, where it found the match m, if
// matched says it did.
func (p *Pane) linkAt(m vte.Match, matched bool, x, y float64, then func(l link, ok bool)) bool {
	// The session's host when the link was found, should the pane change session while
	// tmux is asked.
	host := p.hostName
	col, row := p.term.CellAt(x, y)
	h, aw, readLines := p.readsPaneLines(m, p.atEdge(m, matched, row))
	fromVTE := func() {
		if !matched {
			then(link{}, false)
			return
		}
		dir := ""
		if aw != nil {
			dir = aw.Path
		}
		l := linkReadings(m, p.linkTags[m.Tag], dir, host)
		l.shown = m.Text
		p.noteLocal(l, p.linkTags[m.Tag])
		then(l, true)
	}
	if !readLines {
		if !matched {
			return false
		}
		fromVTE()
		return true
	}

	window, generation := aw.ID, p.generation
	runAsync(p.win.app, func(ctx context.Context) (linkResult, error) {
		layout, err := h.client.WindowLayout(ctx, window)
		if err != nil {
			return linkResult{}, err
		}
		pane, paneCol, paneRow := layout.PaneAt(col, row)
		switch {
		case pane == nil:
			return linkResult{}, nil
		case pane.InMode:
			return linkResult{useVTE: true}, nil
		}
		lines, err := h.client.PaneLines(ctx, pane.ID)
		if err != nil {
			return linkResult{}, err
		}
		text, kind, span, found := linkInLines(lines, pane.Width, paneCol, paneRow)
		// From the pane's cells to the screen's.
		span.left, span.top = pane.Left, span.top+pane.Top+layout.Top
		return linkResult{text: text, kind: kind, dir: pane.Path, span: span, found: found}, nil
	}, func(r linkResult, err error) {
		if p.closed || generation != p.generation {
			return
		}
		switch {
		case err != nil:
			p.win.app.log.Debug("Could not read the pane's lines: going by the terminal", zap.Error(err))
			fromVTE()
		case r.useVTE:
			fromVTE()
		case !r.found:
			then(link{}, false)
		default:
			l := linkReadings(vte.Match{Text: r.text}, r.kind, r.dir, host)
			l.span, l.shown = r.span, r.text
			p.noteLocal(l, r.kind)
			then(l, true)
		}
	})
	return true
}

// atEdge reports whether a link at a row of the terminal, where it found the match m if
// matched says it did, may be broken at the terminal's right edge: the match reaches the
// edge, or one in the row above does. The terminal only joins the lines it wrapped
// itself, not those a program broke at its width.
func (p *Pane) atEdge(m vte.Match, matched bool, row int) bool {
	cols, _ := p.term.Size()
	if matched {
		if e, ok := p.term.MatchAtCell(cols-1, row); ok && e.Text == m.Text {
			return true
		}
	}
	if row > 0 {
		if _, ok := p.term.MatchAtCell(cols-1, row-1); ok {
			return true
		}
	}
	return false
}

// noteLocal logs a link in a remote session taken as a file on this machine, which it
// shouldn't be: for finding out how, when it happens.
func (p *Pane) noteLocal(l link, kind linkKind) {
	if l.host != LocalHost && strings.HasPrefix(strings.ToLower(l.uri), "file:") {
		p.win.app.log.Warn("A link in a remote session was taken as a file on this machine",
			zap.String("host", l.host), zap.String("text", l.shown), zap.Int("kind", int(kind)),
			zap.String("uri", l.uri), zap.String("file", l.file))
	}
}

// readsPaneLines reports whether links are looked for in tmux's copy of the pane's lines,
// rather than in what the terminal shows, for a point where the terminal found the match
// m, if any, and returns the host and window to ask for them. In a window of one pane as
// wide as the terminal, which the terminal wraps, they're only read for a link that may
// be broken at its edge, as edge says.
func (p *Pane) readsPaneLines(m vte.Match, edge bool) (*Host, *tmux.Window, bool) {
	h, s := p.win.app.lookup(p.SessionKey())
	var aw *tmux.Window
	if s != nil {
		aw = s.ActiveWindow()
	}
	cols, _ := p.term.Size()
	if !p.running || m.Hyperlink || aw == nil || aw.InMode || (aw.Panes <= 1 && aw.Width == cols && !edge) ||
		h.version == "" || tmux.CaptureCrashes(h.version) {
		return h, aw, false
	}
	return h, aw, true
}

// programWantsMouse reports whether the program in the pane's active tmux pane has asked
// for mouse events.
func (p *Pane) programWantsMouse() bool {
	if !p.running {
		return false
	}
	if _, s := p.win.app.lookup(p.SessionKey()); s != nil {
		if aw := s.ActiveWindow(); aw != nil {
			return aw.MouseReporting
		}
	}
	return false
}

// showDropZone highlights the part of the pane a session would drop into.
func (p *Pane) showDropZone(zone dropZone) {
	w, h := p.stack.GetAllocatedWidth(), p.stack.GetAllocatedHeight()
	halign, valign := gtk.ALIGN_FILL, gtk.ALIGN_FILL
	width, height := -1, -1
	switch zone {
	case zoneLeft:
		halign, width = gtk.ALIGN_START, w/2 //nolint:mnd // half
	case zoneRight:
		halign, width = gtk.ALIGN_END, w/2 //nolint:mnd
	case zoneTop:
		valign, height = gtk.ALIGN_START, h/2 //nolint:mnd
	case zoneBottom:
		valign, height = gtk.ALIGN_END, h/2 //nolint:mnd
	case zoneCenter:
	}
	p.dropZone.SetHAlign(halign)
	p.dropZone.SetVAlign(valign)
	p.dropZone.SetSizeRequest(width, height)
	p.dropZone.Show()
}

// hideDropZone removes the drop highlight.
func (p *Pane) hideDropZone() {
	p.dropZone.Hide()
}

// Mouse wheel scrolling of tmux history.
const (
	// scrollLines is how many lines one wheel step scrolls, before acceleration.
	scrollLines = 3
	// Wheel events closer together than scrollStreakGap speed up scrolling; a pause of
	// scrollStreakReset, or a change of direction, starts again at normal speed.
	scrollStreakGap   = 90 * time.Millisecond
	scrollStreakReset = 300 * time.Millisecond
	// scrollAcceleration is the extra speed of each quick event in a streak, up to
	// scrollMaxSpeed times normal.
	scrollAcceleration = 0.35
	scrollMaxSpeed     = 15.0
	// scrollDownWindow is how long after scrolling up a scroll down can still be in
	// copy mode, when the last poll hasn't seen copy mode yet.
	scrollDownWindow = 2 * time.Second
)

// onScroll scrolls tmux's history with the mouse wheel, faster as the wheel spins faster.
// It scrolls tmux itself, entering copy mode, so it works whether or not tmux's mouse
// option is on. Programs using the mouse or the alternate screen, such as vim and less,
// get the wheel instead, as with tmux's own wheel binding.
func (p *Pane) onScroll(ev *gdk.EventScroll) bool {
	if !p.running || ev.State()&gdk.CONTROL_MASK != 0 {
		return false
	}
	_, s := p.win.app.lookup(p.SessionKey())
	if s == nil {
		return false
	}
	aw := s.ActiveWindow()
	if aw == nil || aw.PaneID == "" || aw.AlternateScreen || aw.MouseReporting {
		return false
	}

	var steps float64
	switch ev.Direction() {
	case gdk.SCROLL_UP:
		steps = -1
	case gdk.SCROLL_DOWN:
		steps = 1
	case gdk.SCROLL_SMOOTH:
		steps = ev.DeltaY()
	case gdk.SCROLL_LEFT, gdk.SCROLL_RIGHT:
		return false
	}
	if steps == 0 {
		return true
	}

	now := time.Now()
	gap := now.Sub(p.lastScroll)
	reversed := p.scrollPending != 0 && (steps < 0) != (p.scrollPending < 0)
	switch {
	case gap > scrollStreakReset || reversed:
		p.scrollStreak = 0
		p.scrollPending = 0
	case gap < scrollStreakGap:
		p.scrollStreak++
	}
	p.lastScroll = now
	if steps < 0 {
		p.lastScrollUp = now
	} else if !aw.InMode && p.scrollState.Position == 0 && now.Sub(p.lastScrollUp) > scrollDownWindow {
		// Already at the bottom: there's nothing to scroll down to.
		return true
	}

	speed := min(1+float64(p.scrollStreak)*scrollAcceleration, scrollMaxSpeed)
	p.scrollPending += steps * scrollLines * speed
	p.flushScroll()
	return true
}

// flushScroll sends the pending scroll to tmux, one command at a time, so a fast wheel or
// a scrollbar drag becomes a few large scrolls rather than a queue of small ones. A
// scrollbar position wins over wheel movement.
func (p *Pane) flushScroll() {
	if p.scrolling || !p.running {
		return
	}
	h, s := p.win.app.lookup(p.SessionKey())
	if s == nil {
		return
	}
	aw := s.ActiveWindow()
	if aw == nil || aw.PaneID == "" {
		return
	}

	var lines int
	if p.hasTarget {
		// Lines down to go from the current position to the target.
		lines = p.scrollState.Position - p.scrollTarget
		p.hasTarget = false
		p.scrollPending = 0
	} else {
		lines = int(p.scrollPending)
		p.scrollPending -= float64(lines)
	}
	if lines == 0 {
		return
	}
	pane := aw.PaneID
	p.scrolling = true
	runAsync(p.win.app, func(ctx context.Context) (tmux.ScrollState, error) {
		return h.client.ScrollPane(ctx, pane, lines)
	}, func(st tmux.ScrollState, err error) {
		p.scrolling = false
		if err != nil {
			// Scrolling down outside copy mode fails, which is fine.
			p.win.app.log.Debug("Scroll failed", zap.Error(err))
		} else {
			p.scrollState = st
			p.showScroll(st)
		}
		p.flushScroll()
	})
}

// updateScrollbar shows the scrollbar for the latest snapshot. It's hidden when there's
// no history, or the program is on the alternate screen, where tmux keeps none.
func (p *Pane) updateScrollbar() {
	visible := false
	if _, s := p.win.app.lookup(p.SessionKey()); p.running && s != nil {
		if aw := s.ActiveWindow(); aw != nil && !aw.AlternateScreen && aw.Scroll.History > 0 {
			visible = true
			// A scroll in flight will report a newer position than the snapshot.
			if !p.scrolling && !p.hasTarget {
				p.scrollState = aw.Scroll
				p.showScroll(aw.Scroll)
			}
		}
	}
	p.scrollbar.SetVisible(visible)
}

// showScroll moves the scrollbar to a scroll state, unless it's being dragged.
func (p *Pane) showScroll(st tmux.ScrollState) {
	if p.barHeld {
		return
	}
	total := float64(st.History + st.Height)
	page := float64(max(st.Height, 1))
	p.settingBar = true
	p.scrollAdj.Configure(float64(st.History-st.Position), 0, total, 1, page, page)
	p.settingBar = false
}

// Zoom changes the font scale by steps, or resets it when steps is 0: of the markdown
// file the pane shows, or else of its terminal.
func (p *Pane) Zoom(steps int) {
	if p.file != nil && p.stack.GetVisibleChildName() == pageFile {
		p.file.md.zoomBy(steps)
		return
	}
	p.term.SetFontScale(zoomed(p.term.FontScale(), steps))
}

// zoomed is a scale changed by zoom steps, within the zoom limits, or 1 when steps is 0.
func zoomed(scale float64, steps int) float64 {
	if steps == 0 {
		return 1
	}
	for ; steps > 0; steps-- {
		scale *= zoomStep
	}
	for ; steps < 0; steps++ {
		scale /= zoomStep
	}
	return min(max(scale, minZoom), maxZoom)
}
