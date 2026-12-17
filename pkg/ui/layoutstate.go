package ui

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/gotk3/gotk3/glib"
	"github.com/gotk3/gotk3/gtk"
)

// Directions of a saved split.
const (
	savedSplitRight = "right"
	savedSplitDown  = "down"
)

// savedNode is a pane or a split of a saved page. A pane names its session by host and
// name, not tmux's ID, which a restarted tmux server doesn't keep; a pane with neither
// was empty. A split has both children, and the share of its width or height the first
// has.
type savedNode struct {
	Host    string     `json:"host,omitempty"    yaml:"host,omitempty"`
	Session string     `json:"session,omitempty" yaml:"session,omitempty"`
	Split   string     `json:"split,omitempty"   yaml:"split,omitempty"`
	Ratio   float64    `json:"ratio,omitempty"   yaml:"ratio,omitempty"`
	First   *savedNode `json:"first,omitempty"   yaml:"first,omitempty"`
	Second  *savedNode `json:"second,omitempty"  yaml:"second,omitempty"`
}

// savedPage is a saved page of a window.
type savedPage struct {
	Name   string     `json:"name"             yaml:"name"`
	Layout *savedNode `json:"layout,omitempty" yaml:"layout,omitempty"`
}

// wantedSession is the session a restored pane is to show once its host's sessions are
// known.
type wantedSession struct {
	host, name string
}

// saveNode describes a node of a layout, or returns nil for one with nothing to keep: a
// file preview, which a split then leaves out.
func (w *Window) saveNode(n node) *savedNode {
	switch n := n.(type) {
	case *Pane:
		switch {
		case n.file != nil:
			return nil
		case n.want.host != "":
			return &savedNode{Host: n.want.host, Session: n.want.name}
		case n.lost.host != "" && !n.running:
			return &savedNode{Host: n.lost.host, Session: n.lost.name}
		case n.running || n.awaitsReattach():
			// Running, or detached from a session still running.
			host, _ := splitKey(n.SessionKey())
			if _, s := w.app.lookup(n.SessionKey()); s != nil {
				return &savedNode{Host: host, Session: s.Name}
			}
		}
		return &savedNode{}
	case *split:
		first, second := w.saveNode(n.first), w.saveNode(n.second)
		if first == nil || second == nil {
			if first == nil {
				return second
			}
			return first
		}
		saved := &savedNode{Split: savedSplitRight, First: first, Second: second}
		size := n.paned.GetAllocatedWidth()
		if n.orientation == gtk.ORIENTATION_VERTICAL {
			saved.Split = savedSplitDown
			size = n.paned.GetAllocatedHeight()
		}
		if size > 1 {
			saved.Ratio = float64(n.paned.GetPosition()) / float64(size)
		} else {
			saved.Ratio = n.ratio
		}
		return saved
	}
	return nil
}

// describe describes the window, with its pages, to open again. It returns false for a
// window with no session in it, such as one previewing a file, which isn't kept.
func (w *Window) describe() (restoredWindow, bool) {
	w.storePage()
	r := restoredWindow{Sidebar: w.sidebar.root.GetVisible(), Maximized: w.window.IsMaximized()}
	r.X, r.Y = w.window.GetPosition()
	r.Width, r.Height = w.window.GetSize()
	sessions := false
	for i, pg := range w.pages {
		saved := w.saveNode(pg.layout.root)
		if saved == nil {
			saved = &savedNode{}
		}
		sessions = sessions || hasSession(saved)
		r.Pages = append(r.Pages, savedPage{Name: pg.name, Layout: saved})
		if pg == w.page {
			r.Page = i
		}
	}
	return r, sessions
}

// hasSession reports whether a saved node shows a session.
func hasSession(n *savedNode) bool {
	if n == nil {
		return false
	}
	return n.Session != "" || hasSession(n.First) || hasSession(n.Second)
}

// restorePages gives a new window the pages of a saved one, in place of its first page.
func (w *Window) restorePages(pages []savedPage, current int) {
	first := w.page
	for _, saved := range pages {
		p := newPane(w)
		pg := w.addPage(saved.Name, p, len(w.pages))
		w.restoreNode(pg.layout, p, saved.Layout)
		pg.active, pg.terminal = pg.layout.root.firstLeaf(), pg.layout.root.firstLeaf()
	}
	if len(w.pages) > 1 {
		// The window's own first page, empty, goes.
		w.showPage(w.pages[1])
		w.closePage(first)
	}
	if current >= 0 && current < len(w.pages) {
		w.showPage(w.pages[current])
	}
}

// restoreNode lays out a saved node in the pane target: a split splits it, and a pane
// waits for its session.
func (w *Window) restoreNode(l *layout, target *Pane, n *savedNode) {
	switch {
	case n == nil || (n.Split == "" && n.Session == ""):
		target.showEmpty("Empty pane", "Choose a session from the list, or start a new one.", false)
	case n.Split == "":
		w.awaitSession(target, n.Host, n.Session)
	default:
		orientation := gtk.ORIENTATION_HORIZONTAL
		if n.Split == savedSplitDown {
			orientation = gtk.ORIENTATION_VERTICAL
		}
		second := newPane(w)
		s := l.Split(target, second, orientation, false)
		s.restoreRatio(n.Ratio)
		w.restoreNode(l, target, n.First)
		w.restoreNode(l, second, n.Second)
	}
}

// restoreRatio puts a split's divider where it was, as a share of its size, once it has
// one: a page not shown isn't given a size until it is.
func (s *split) restoreRatio(ratio float64) {
	if ratio <= 0 || ratio >= 1 {
		return
	}
	s.ratio = ratio
	var handler glib.SignalHandle
	handler = s.paned.Connect("size-allocate", func() {
		size := s.paned.GetAllocatedWidth()
		if s.orientation == gtk.ORIENTATION_VERTICAL {
			size = s.paned.GetAllocatedHeight()
		}
		if size <= 1 {
			return
		}
		s.paned.HandlerDisconnect(handler)
		glib.IdleAdd(func() {
			s.paned.SetPosition(int(s.ratio * float64(size)))
			s.ratio = 0
		})
	})
}

// awaitSession has a pane show a session, by host and name, once the host's sessions are
// known: now, if they are.
func (w *Window) awaitSession(p *Pane, host, name string) {
	h := w.app.host(host)
	if h == nil {
		p.showEmpty("Host not listed", fmt.Sprintf("“%s” was on %s, which isn’t one of the hosts listed.", name, host), false)
		return
	}
	p.want = wantedSession{host: host, name: name}
	w.app.wanting++
	if h.polled {
		w.app.showWanted(h)
		return
	}
	p.showEmpty("Opening “"+name+"”", "Waiting for "+host+"… "+lostHint, false)
}

// showWanted shows, in the panes waiting for them, a host's sessions as they now are:
// each pane's session, or why it can't be shown.
func (a *App) showWanted(h *Host) {
	if a.wanting == 0 {
		return
	}
	a.wanting = 0
	for w := range a.windows {
		changed := false
		for _, p := range w.allPanes() {
			switch {
			case p.want.host == "" || p.closed:
				continue
			case p.want.host != h.Name:
				a.wanting++
				continue
			}
			name := p.want.name
			if h.err != nil {
				p.showEmpty("Opening “"+name+"”", fmt.Sprintf("Could not reach %s yet: %v. %s", h.Name, h.err, lostHint), false)
				a.wanting++
				continue
			}
			p.want = wantedSession{}
			changed = true
			if s := a.findSession(h.Name, name); s != nil {
				p.Show(sessionKey(h.Name, s.ID))
			} else {
				// It waits for the session, as for one lost with its server.
				p.lost = lostSession{host: h.Name, name: name}
				p.showLost(true)
			}
		}
		if changed {
			w.refresh()
		}
	}
}

// windowsSaveInterval is how often, in seconds, the open windows are saved if they
// changed, so a crash or a kill loses little.
const windowsSaveInterval = 5

// saveWindows remembers the open windows, with their pages, to open again at the next
// start.
func (a *App) saveWindows() {
	if !a.cfg.Behaviour.RestoreWindows {
		return
	}
	windows, saved := a.describeWindows()
	a.state.Windows, a.savedWindows = windows, saved
	a.saveState()
}

// describeWindows describes the open windows to open again, and returns them with a
// form of them that compares equal for the same windows in any order.
func (a *App) describeWindows() ([]restoredWindow, string) {
	windows := []restoredWindow{}
	for w := range a.windows {
		if r, ok := w.describe(); ok {
			windows = append(windows, r)
		}
	}
	keys := make([]string, 0, len(windows))
	for _, r := range windows {
		data, _ := json.Marshal(r)
		keys = append(keys, string(data))
	}
	slices.Sort(keys)
	data, _ := json.Marshal(keys)
	return windows, string(data)
}

// keepWindowsSaved saves the open windows every few seconds while they've changed, as
// well as when the application closes.
func (a *App) keepWindowsSaved() {
	if a.keepingWindows {
		return
	}
	a.keepingWindows = true
	glib.TimeoutSecondsAdd(windowsSaveInterval, func() bool {
		if a.cfg.Behaviour.RestoreWindows && len(a.windows) > 0 && !a.quitting && !a.restarting {
			if windows, saved := a.describeWindows(); saved != a.savedWindows {
				a.state.Windows, a.savedWindows = windows, saved
				a.saveState()
			}
		}
		return true
	})
}
