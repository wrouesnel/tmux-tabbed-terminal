package ui

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// lostSession is the session a pane is to show once it's back: one it showed when its
// tmux server ended under it, as in a crash, or its host went out of reach, or a restored
// pane's session which wasn't running. The pane keeps its place, and returns to the
// session by itself once it's back, unless another is shown in it first.
type lostSession struct {
	host, id, name string
}

// Recovering a resumable server: how long it's given to start and take up its sessions,
// which takes about a second for a hundred, more on a slow host, and how often it's
// tried, or asked for them, meanwhile.
const (
	recoverWait  = 10 * time.Second
	recoverEvery = 250 * time.Millisecond
)

// serverLost reports whether a pane's tmux client ended because its server did, under
// it: the host has no server, or no sessions, now, and the client failed, as one does
// when its server crashes, or is killed with kill-server, as to upgrade tmux. A client
// whose last session ended, or which detached, exits without an error.
func serverLost(snap *tmux.Snapshot, exitErr error) bool {
	return snap != nil && len(snap.Sessions) == 0 && exitErr != nil
}

// selfReattachGap is how long after reattaching by itself a pane may do so again.
const selfReattachGap = 30 * time.Second

// mayReattachItself reports whether the pane may reattach by itself, after its resumable
// server came back: not if it did so lately, so a client that keeps failing waits for
// Reattach instead. It notes that it does.
func (p *Pane) mayReattachItself() bool {
	now := time.Now()
	if now.Sub(p.reattachedItself) < selfReattachGap {
		return false
	}
	p.reattachedItself = now
	return true
}

// loseSession has a pane wait for the session it showed, which ended with its tmux
// server.
func (p *Pane) loseSession(lost lostSession) {
	p.lost = lost
	p.showLost(false)
}

// What a pane waiting for its session said of its host.
const (
	lostReachable = iota
	lostUnreachable
	lostAdopting
)

// lostState is what a pane waiting for a session on h says of it.
func lostState(h *Host) int {
	switch {
	case h == nil:
		return lostReachable
	case h.adopting.Load():
		return lostAdopting
	case h.err != nil:
		return lostUnreachable
	}
	return lostReachable
}

// lostHint is the end of what a pane waiting for its session says.
const lostHint = "The pane returns to it once it's back, or shows a session dropped on it."

// showLost says the pane waits for the session it lost. again says it was looked for and
// isn't back yet.
func (p *Pane) showLost(again bool) {
	where := " on " + p.lost.host
	if p.lost.host == LocalHost {
		where = ""
	}
	name := p.lost.name
	var title, hint string
	h := p.win.app.host(p.lost.host)
	p.lostShown = lostState(h)
	switch {
	case p.lostShown == lostAdopting:
		title = "Switching tmux to the resumable build"
		hint = fmt.Sprintf("tmux%s is being switched, keeping its sessions. “%s” was there.", where, name)
	case p.lostShown == lostUnreachable:
		title = "Disconnected"
		hint = fmt.Sprintf("Could not reach %s: %v. “%s” was there.", h.Name, h.err, name)
	case again:
		title = "Waiting for “" + name + "”"
		hint = fmt.Sprintf("“%s” isn't running%s.", name, where)
	default:
		title = "tmux server ended"
		hint = fmt.Sprintf("“%s” ended with its tmux server%s.", name, where)
	}
	p.showEmpty(title, hint+" "+lostHint, true)
}

// findLost returns a lost session's key once it's back: the session with the same ID and
// name, as the resumable build of tmux keeps them, or else with the same name, as when it
// was started again by hand or by a plugin. It's "" while there's none.
func (a *App) findLost(lost lostSession) string {
	h := a.host(lost.host)
	if h == nil || h.snapshot == nil {
		return ""
	}
	byName := ""
	for _, s := range h.snapshot.Sessions {
		if s.Name != lost.name {
			continue
		}
		if s.ID == lost.id {
			return sessionKey(h.Name, s.ID)
		}
		if byName == "" {
			byName = sessionKey(h.Name, s.ID)
		}
	}
	return byName
}

// reattachLost returns a pane to the session it lost, if it's back, and otherwise leaves
// it waiting.
func (p *Pane) reattachLost() {
	if key := p.win.app.findLost(p.lost); key != "" {
		p.Show(key)
		return
	}
	p.showLost(true)
}

// returnLost returns the panes waiting for sessions of a host to those that are back, as
// its sessions are read. The others say again what they wait for, if the host has come
// into reach or gone out of it.
func (a *App) returnLost(h *Host) {
	for w := range a.windows {
		for _, p := range w.allPanes() {
			if p.closed || p.running || p.file != nil || p.lost.host != h.Name {
				continue
			}
			if key := a.findLost(p.lost); key != "" && !h.adopting.Load() {
				p.Show(key)
			} else if p.lostShown != lostState(h) {
				p.showLost(true)
			}
		}
	}
}

// reattachLostOn returns the panes waiting for sessions of a host to those that are back.
func (a *App) reattachLostOn(host string) {
	for w := range a.windows {
		for _, p := range w.allPanes() {
			if !p.closed && !p.running && p.lost.host == host {
				p.reattachLost()
			}
		}
	}
}

// recoverServer starts a resumable host's tmux server again after it ended under its
// clients, which takes up its saved sessions, and returns the panes that showed them.
func (a *App) recoverServer(h *Host) {
	if a.recovering[h.Name] || !a.resumable[h.Name].wasActive() {
		return
	}
	a.recovering[h.Name] = true
	runAsync(a, func(context.Context) (*tmux.Snapshot, error) {
		// It takes longer than a command's usual time.
		ctx, cancel := context.WithTimeout(a.ctx, recoverWait+commandTimeout)
		defer cancel()
		deadline := time.Now().Add(recoverWait)
		// While the crashed server is still going, as when it's writing its core, starting
		// another fails: it's tried again.
		for {
			err := h.client.StartServer(ctx)
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				return nil, err
			}
			time.Sleep(recoverEvery)
		}
		// The sessions are back once it has started; they're asked for until they are,
		// to be sure.
		for {
			snap, err := h.client.Snapshot(ctx)
			if err != nil || len(snap.Sessions) > 0 || time.Now().After(deadline) {
				return snap, err
			}
			time.Sleep(recoverEvery)
		}
	}, func(snap *tmux.Snapshot, err error) {
		delete(a.recovering, h.Name)
		if a.host(h.Name) != h {
			return
		}
		if err != nil {
			a.log.Warn("Could not start the tmux server again", zap.String("host", h.Name), zap.Error(err))
			return
		}
		a.log.Info("Started the tmux server again", zap.String("host", h.Name), zap.Int("sessions", len(snap.Sessions)))
		a.applySnapshot(h, snap, nil)
		a.reattachLostOn(h.Name)
	})
}
