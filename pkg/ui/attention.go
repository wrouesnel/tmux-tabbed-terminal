package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gotk3/gotk3/glib"
	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// bellReason is what a session that rang the bell is shown as asking.
const bellReason = "Rang the bell"

// attentionRequest is a session's request for attention.
type attentionRequest struct {
	key    string
	reason string
	// since is when it was first seen.
	since time.Time
}

// attentionState is what the application knows of the sessions asking for attention.
type attentionState struct {
	// requests are the sessions asking, oldest first.
	requests []attentionRequest
	// dismissed are requests taken back here, by session key, with their reason, which
	// stay hidden until the session stops asking or asks for something else: tmux
	// clears its option a moment later, and a bell's flag only once the window shows.
	dismissed map[string]string
	// notified is set once a desktop notification has been sent for a session's request.
	notified map[string]bool
	// The rest is updateAttention's scratch space, kept between polls to keep allocations
	// down on long runs: spare is the requests before last, for the next ones.
	spare          []attentionRequest
	asking, viewed map[string]bool
}

// attention returns the attention settings in effect: Preferences' choices over the
// configuration file's.
func (a *App) attention() AttentionConfig {
	return a.state.Attention.over(a.cfg.Attention)
}

// setAttentionPrefs remembers a choice made in Preferences and shows it.
func (a *App) setAttentionPrefs(prefs AttentionPrefs) {
	a.state.Attention = prefs
	a.saveState()
	a.updateAttention(time.Now())
	a.refreshAll()
}

// sessionAttention returns what a session asks for attention with, or "": its
// @ttt-attention option, or a bell where bells count.
func sessionAttention(s *tmux.Session, bell bool) string {
	if reason := s.Attention(); reason != "" {
		return reason
	}
	if bell && s.Bell() {
		return bellReason
	}
	return ""
}

// attentionReason returns why a session asks for attention, and whether it does.
func (a *App) attentionReason(key string) (string, bool) {
	if r := requestOf(a.attn.requests, key); r != nil {
		return r.reason, true
	}
	return "", false
}

// attentionCount is how many sessions ask for attention.
func (a *App) attentionCount() int { return len(a.attn.requests) }

// updateAttention reads every host's sessions' requests for attention, and reports
// whether they changed. Requests of sessions a focused window shows are taken back
// when they're cleared on viewing.
func (a *App) updateAttention(now time.Time) bool {
	cfg := a.attention()
	st := &a.attn
	if st.dismissed == nil {
		st.dismissed, st.notified = map[string]string{}, map[string]bool{}
		st.asking, st.viewed = map[string]bool{}, map[string]bool{}
	}
	viewed := st.viewed
	clear(viewed)
	if cfg.Clear == clearOnViewing {
		a.viewedSessions(viewed)
	}
	was := st.requests
	requests := st.spare[:0]
	asking := st.asking
	clear(asking)
	for _, h := range a.hosts {
		for _, s := range h.snapshot.Sessions {
			reason := sessionAttention(s, cfg.Bell)
			key := a.key(h.Name, s.ID)
			if reason == "" {
				continue
			}
			asking[key] = true
			if dismissed, ok := st.dismissed[key]; ok && dismissed == reason {
				continue
			}
			delete(st.dismissed, key)
			if viewed[key] {
				a.takeBackAttention(h, s, key, reason)
				continue
			}
			since := now
			if old := requestOf(was, key); old != nil && old.reason == reason {
				since = old.since
			} else {
				delete(st.notified, key)
			}
			requests = append(requests, attentionRequest{key: key, reason: reason, since: since})
		}
	}
	// What a session no longer asks for is forgotten.
	for key := range st.dismissed {
		if !asking[key] {
			delete(st.dismissed, key)
		}
	}
	for key := range st.notified {
		if !asking[key] {
			delete(st.notified, key)
		}
	}
	slices.SortStableFunc(requests, func(x, y attentionRequest) int { return x.since.Compare(y.since) })
	st.requests, st.spare = requests, was
	if cfg.Notify {
		a.notifyAttention()
	}
	return !slices.Equal(was, requests)
}

// requestOf returns the request of a session in requests, or nil.
func requestOf(requests []attentionRequest, key string) *attentionRequest {
	for i := range requests {
		if requests[i].key == key {
			return &requests[i]
		}
	}
	return nil
}

// viewedSessions adds the sessions shown in a pane of a focused window to viewed.
func (a *App) viewedSessions(viewed map[string]bool) {
	for w := range a.windows {
		if !w.window.IsActive() {
			continue
		}
		for _, p := range w.panes() {
			if p.Running() && p.file == nil {
				viewed[p.SessionKey()] = true
			}
		}
	}
}

// dismissAttention takes back a session's request for attention, from the pane's ✕ or
// the session's menu, or as a key is pressed in it.
func (a *App) dismissAttention(key string) {
	reason, ok := a.attentionReason(key)
	if !ok {
		return
	}
	h, s := a.lookup(key)
	if s == nil {
		return
	}
	a.takeBackAttention(h, s, key, reason)
	a.attn.requests = slices.DeleteFunc(a.attn.requests, func(r attentionRequest) bool { return r.key == key })
	a.refreshAll()
}

// takeBackAttention hides a session's request for attention and clears it in tmux, so
// every client of the session sees it go.
func (a *App) takeBackAttention(h *Host, s *tmux.Session, key, reason string) {
	a.attn.dismissed[key] = reason
	if reason == bellReason && s.Attention() == "" {
		// tmux clears a bell's flag itself once the window shows.
		return
	}
	runAsync(a, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, h.client.ClearAttention(ctx, s)
	}, func(_ struct{}, err error) {
		if err != nil {
			a.log.Warn("Could not clear a session's request for attention", zap.String("host", h.Name),
				zap.String("session", s.Name), zap.Error(err))
		}
		h.requestPoll()
	})
}

// noteTyping takes back the request for attention of the session a key was pressed in,
// when requests are cleared on typing.
func (a *App) noteTyping(key string) {
	if a.attention().Clear != clearOnTyping || key == "" {
		return
	}
	if _, ok := a.attentionReason(key); ok {
		a.dismissAttention(key)
	}
}

// notifyAttention sends a desktop notification for each new request while no window is
// focused. Clicking it shows the session.
func (a *App) notifyAttention() {
	for w := range a.windows {
		if w.window.IsActive() {
			return
		}
	}
	for _, r := range a.attn.requests {
		if a.attn.notified[r.key] {
			continue
		}
		a.attn.notified[r.key] = true
		h, s := a.lookup(r.key)
		if s == nil {
			continue
		}
		title := s.Name + " needs attention"
		if !h.Local() {
			title = fmt.Sprintf("%s on %s needs attention", s.Name, h.Name)
		}
		n := glib.NotificationNew(title)
		n.SetBody(r.reason)
		n.SetDefaultAction("app.show-session::" + r.key)
		a.gtkApp.SendNotification("attention-"+r.key, n)
	}
}

// showSessionFromNotification raises a window and shows a session in it.
func (a *App) showSessionFromNotification(key string) {
	w := a.activeWindow()
	if w == nil {
		return
	}
	for win := range a.windows {
		if win.showsSession(key) {
			w = win
			break
		}
	}
	w.window.Present()
	if !w.showsSession(key) {
		w.ShowSession(key)
	}
}

// attentionTitle is what the title bar says while sessions need attention, or "".
func (a *App) attentionTitle() string {
	n := a.attentionCount()
	switch {
	case n == 0 || !a.attention().TitleBar:
		return ""
	case n == 1:
		return "1 session needs attention"
	default:
		return fmt.Sprintf("%d sessions need attention", n)
	}
}

// attentionSubtitle describes a request for a list row: its reason, after its host when
// there are several.
func attentionSubtitle(host, reason string, multipleHosts bool) string {
	reason = strings.Join(strings.Fields(reason), " ")
	if multipleHosts {
		return host + " · " + reason
	}
	return reason
}
