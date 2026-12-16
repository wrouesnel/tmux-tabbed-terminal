package ui

import (
	"context"
	"fmt"
	"time"

	"github.com/gotk3/gotk3/glib"
	"github.com/pkg/errors"
	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/gtkx"
)

// While the resumable build's adopt-server switches a running server to itself, it marks
// the server's socket, and the server mustn't be polled or attached to: clients
// reattaching keep the old server reading its panes, which it may then not hand over
// exactly, and load it when it's most fragile. So the application leaves the host alone
// until the mark goes, and its panes wait for their sessions, which the resumable server
// then has, with the same IDs.

const (
	// adoptWatch is how long after the application starts adopt-server, as part of an
	// install which may wait on sudo's password, every poll looks for it first.
	adoptWatch = 30 * time.Minute
	// rescueWatch is how long after adopt-server finishes a session of rescued programs
	// is looked for.
	rescueWatch = 3 * time.Minute
	// rescuedSession is the session the resumable build puts programs it rescued in, when
	// it couldn't restore its sessions, one window each, without their screens or layout.
	rescuedSession = "rescued"
)

// errAdopting is the error of reading a host's sessions while adopt-server switches its
// server, which isn't asked.
var errAdopting = errors.New("adopt-server is switching the tmux server")

// poll reads the host's state and hands it to the main loop. It returns false once ctx is
// cancelled. lastErr is the last error logged, so a persistent one is logged once.
func (a *App) poll(ctx context.Context, h *Host, lastErr *string, apply func()) bool {
	// The client's Timeout bounds the poll: a context with a deadline would be one more
	// made for every poll.
	snap, err := h.client.Snapshot(ctx)
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		// The server may be failing because adopt-server is switching it.
		if a.adoptionUnderway(ctx, h, true) {
			return true
		}
		if err.Error() != *lastErr {
			a.log.Warn("Could not read tmux sessions", zap.String("host", h.Name), zap.Error(err))
		}
		*lastErr = err.Error()
	} else {
		*lastErr = ""
	}
	h.result.Lock()
	h.result.snap, h.result.err = snap, err
	queue := !h.result.pending
	h.result.pending = true
	h.result.Unlock()
	if queue {
		gtkx.Invoke(apply)
	}
	return true
}

// adoptionUnderway reports whether adopt-server is switching the host's server, looking if
// it is, or might be: when asked to, as when the server failed, while it was, and for a
// while after the application started it. It's called off the main loop, and has the
// main loop told when that changes.
func (a *App) adoptionUnderway(ctx context.Context, h *Host, ask bool) bool {
	if !ask && !h.adopting.Load() && time.Now().UnixNano() >= h.adoptWatchUntil.Load() {
		return false
	}
	adopting, err := h.client.Adopting(ctx)
	if err != nil {
		// It can't be told: as it was.
		return h.adopting.Load()
	}
	if h.adopting.Swap(adopting) != adopting {
		if adopting {
			// The control client is attached too.
			h.client.Close()
		}
		a.log.Info("adopt-server switching the tmux server", zap.String("host", h.Name), zap.Bool("underway", adopting))
		gtkx.Invoke(func() { a.adoptingChanged(h, adopting) })
	}
	return adopting
}

// watchAdoption has the host looked at for adopt-server at every poll for a while, as when
// the application starts it.
func (h *Host) watchAdoption() {
	h.adoptWatchUntil.Store(time.Now().Add(adoptWatch).UnixNano())
}

// adoptingChanged updates the host's panes waiting for their sessions as adopt-server
// starts or finishes switching its server. Once it has, the resumable server is polled,
// and the panes return to their sessions.
func (a *App) adoptingChanged(h *Host, adopting bool) {
	if a.host(h.Name) != h {
		return
	}
	if adopting {
		h.rescuedBefore = a.findSession(h.Name, rescuedSession) != nil
	} else {
		h.rescueWatchUntil = time.Now().Add(rescueWatch)
		h.requestPoll()
	}
	for w := range a.windows {
		for _, p := range w.allPanes() {
			if !p.closed && !p.running && p.file == nil && p.lost.host == h.Name {
				p.showLost(true)
			}
		}
	}
}

// waitForAdoption has the pane wait for its session while adopt-server switches the
// host's server, rather than attach to it.
func (p *Pane) waitForAdoption(h *Host, id, name string) {
	if name == "" {
		name = p.knownName
	}
	if name == "" {
		name = id
	}
	p.lost = lostSession{host: h.Name, id: id, name: name}
	p.showLost(false)
	p.win.refresh()
}

// noticeRescued tells the user, once, when the resumable build rescued a host's programs
// into a session of their own after adopt-server failed to restore its sessions.
func (a *App) noticeRescued(h *Host) {
	if h.rescueWatchUntil.IsZero() {
		return
	}
	if time.Now().After(h.rescueWatchUntil) {
		h.rescueWatchUntil = time.Time{}
		return
	}
	if h.rescuedBefore || a.findSession(h.Name, rescuedSession) == nil {
		return
	}
	h.rescueWatchUntil = time.Time{}
	w := a.activeWindow()
	if w == nil {
		return
	}
	where := "on " + h.Name
	if h.Local() {
		where = "on this computer"
	}
	glib.IdleAdd(func() {
		w.showInfo("Programs rescued "+where,
			fmt.Sprintf("Switching tmux %s to the resumable build failed partway, and its sessions couldn't be "+
				"restored. Their programs are still running, in the session “%s”, one window each, "+
				"without their layout or what was on their screens.", where, rescuedSession))
	})
}
