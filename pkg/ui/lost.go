package ui

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// lostSession is the session a pane showed when its tmux server ended under it, as in a
// crash. The pane keeps its place, offering to reattach, until the session is back or the
// pane shows something else.
type lostSession struct {
	host, id, name string
}

// Recovering a resumable server: how long its sessions are waited for, and how often
// it's asked for them meanwhile.
const (
	recoverWait  = 5 * time.Second
	recoverEvery = 250 * time.Millisecond
)

// serverLost reports whether a pane's tmux client ended because its server did, under
// it: the host has no server, or no sessions, now, and the client failed, as one does
// when its server crashes, or is killed with kill-server, as to upgrade tmux. A client
// whose last session ended, or which detached, exits without an error.
func serverLost(snap *tmux.Snapshot, exitErr error) bool {
	return snap != nil && len(snap.Sessions) == 0 && exitErr != nil
}

// loseSession has a pane wait for the session it showed, which ended with its tmux
// server.
func (p *Pane) loseSession(lost lostSession) {
	p.lost = lost
	p.showLost(false)
}

// showLost says the pane waits for the session it lost. again says it was looked for and
// isn't back yet.
func (p *Pane) showLost(again bool) {
	where := " on " + p.lost.host
	if p.lost.host == LocalHost {
		where = ""
	}
	title, hint := "tmux server ended",
		fmt.Sprintf("“%s” ended with its tmux server%s. Once it's back, Reattach returns to it.", p.lost.name, where)
	if again {
		title = "Waiting for “" + p.lost.name + "”"
		hint = fmt.Sprintf("“%s” isn't running%s yet. Reattach tries again.", p.lost.name, where)
	}
	p.showEmpty(title, hint, true)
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
	runAsync(a, func(ctx context.Context) (*tmux.Snapshot, error) {
		if err := h.client.StartServer(ctx); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(recoverWait)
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
