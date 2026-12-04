package ui

import (
	"context"
	"html"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/gotk3/gotk3/gtk"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmuxinstall"
)

// hostResumable is what's known of whether a host's tmux server survives its own crash,
// and whether the warning that it doesn't was put off.
type hostResumable struct {
	checked bool
	status  tmux.Resumable
	notNow  bool
	// recheck is set once the host couldn't be polled, or had no sessions: its server
	// may have been replaced, so it's asked again once it has sessions. What it said
	// last is kept meanwhile, to start it again if it was resumable.
	recheck bool
}

// wasActive reports whether the host's server, when last asked, survived a crash.
func (r *hostResumable) wasActive() bool {
	return r != nil && r.checked && r.status.Active
}

// atRisk reports whether a crash of the host's server would end its sessions.
func (r *hostResumable) atRisk() bool {
	return r != nil && r.checked && !r.status.Active
}

// warnResumable reports whether hosts whose tmux doesn't survive a crash are warned of.
// This computer isn't when it's Windows, whose tmux comes with the application.
func (a *App) warnResumable(h *Host) bool {
	return a.cfg.Tmux.WarnNotResumable && (!h.Local() || runtime.GOOS != "windows")
}

// noticeResumable asks a host's tmux server, the first time it's polled with sessions,
// whether it survives its own crash: so a pane can warn when it doesn't, and so it can be
// started again, taking up its sessions, when it does. A host that
// can't be polled, or has no sessions, is asked again later: its server may have been
// replaced.
func (a *App) noticeResumable(h *Host, snap *tmux.Snapshot, err error) {
	old := a.resumable[h.Name]
	if err != nil || snap == nil || len(snap.Sessions) == 0 {
		if old != nil {
			old.recheck = true
		}
		return
	}
	if old != nil && !old.recheck {
		return
	}
	r := &hostResumable{}
	if old != nil {
		r.notNow = old.notNow
	}
	a.resumable[h.Name] = r
	runAsync(a, h.client.ServerResumable, func(status tmux.Resumable, err error) {
		if err != nil || a.resumable[h.Name] != r {
			// Asked again at the next poll.
			if a.resumable[h.Name] == r {
				delete(a.resumable, h.Name)
			}
			return
		}
		r.checked, r.status = true, status
		if r.atRisk() {
			a.refreshAll()
		}
	})
}

// resumableWarningFor returns the host a pane is to warn doesn't survive a crash of its
// tmux server, or "": the host of the pane's session, if the warning wasn't put off or
// declined, no pane before it in warned warns of it, and the pane isn't offering
// Claude Code's hooks.
func (w *Window) resumableWarningFor(p *Pane, warned map[string]bool) string {
	if !p.running || p.file != nil || p.hooksHost != "" {
		return ""
	}
	h, s := w.app.lookup(p.SessionKey())
	if s == nil || warned[h.Name] {
		return ""
	}
	r := w.app.resumable[h.Name]
	if !r.atRisk() || r.notNow || !w.app.warnResumable(h) || slices.Contains(w.app.state.ResumableDeclined, h.Name) {
		return ""
	}
	warned[h.Name] = true
	return h.Name
}

// newResumableBar makes a pane's bar warning that its host's tmux server doesn't survive
// a crash.
func newResumableBar(p *Pane) *gtk.InfoBar {
	bar, _ := gtk.InfoBarNew()
	bar.SetMessageType(gtk.MESSAGE_WARNING)
	addClass(bar, "ttt-resumable-warning")
	p.resumableLabel, _ = gtk.LabelNew("")
	p.resumableLabel.SetXAlign(0)
	p.resumableLabel.SetLineWrap(true)
	content, _ := bar.GetContentArea()
	content.PackStart(p.resumableLabel, true, true, 0)
	p.resumableInstall, _ = gtk.ButtonNewWithMnemonic("_Install…")
	bar.AddActionWidget(p.resumableInstall, gtk.RESPONSE_ACCEPT)
	p.resumableInstall.SetTooltipText("Install the resumable build of tmux on this host")
	bar.AddButton("_Not Now", gtk.RESPONSE_CANCEL)
	bar.AddButton("_Don't Warn Again", gtk.RESPONSE_REJECT)
	bar.Connect("response", func(_ *gtk.InfoBar, response gtk.ResponseType) {
		a, host := p.win.app, p.resumableHost
		if host == "" {
			return
		}
		if response == gtk.RESPONSE_ACCEPT {
			p.win.offerTmuxInstall(p, host)
			return
		}
		if response == gtk.RESPONSE_REJECT {
			if !slices.Contains(a.state.ResumableDeclined, host) {
				a.state.ResumableDeclined = append(a.state.ResumableDeclined, host)
				a.saveState()
			}
		} else if r := a.resumable[host]; r != nil {
			r.notNow = true
		}
		a.refreshAll()
	})
	bar.ShowAll()
	bar.SetNoShowAll(true)
	bar.Hide()
	return bar
}

// resumableWarning is the warning that a host's tmux server doesn't survive a crash, in
// Pango markup, for a server with sessions.
func resumableWarning(host string, status tmux.Resumable, sessions int) string {
	where := "on " + html.EscapeString(host)
	if host == LocalHost {
		where = "on this computer"
	}
	what := "its session and everything running in it end"
	if sessions != 1 {
		what = "its " + strconv.Itoa(sessions) + " sessions and everything running in them end"
	}
	if status.Build {
		return "<b>Crash recovery is turned off for tmux " + where + ".</b>\n" +
			"Its server is the resumable build of tmux (" + html.EscapeString(status.Version) +
			"), but with <tt>resumable</tt> off: if it crashes, " + what + "."
	}
	return "<b>tmux " + where + " can't survive a crash.</b>\n" +
		"If its server crashes, " + what + ". Switching to the resumable build of tmux " +
		"keeps sessions running through a crash of its server."
}

// showResumableWarning shows the pane's warning that a host's tmux server doesn't survive
// a crash, or hides it for "".
func (p *Pane) showResumableWarning(host string) {
	if host != "" {
		h := p.win.app.host(host)
		r := p.win.app.resumable[host]
		if h == nil || r == nil {
			host = ""
		} else {
			sessions := 0
			if h.snapshot != nil {
				sessions = len(h.snapshot.Sessions)
			}
			p.resumableLabel.SetMarkup(resumableWarning(host, r.status, sessions))
			// A build with crash recovery turned off needs it turned on, not installed.
			p.resumableInstall.SetVisible(!r.status.Build)
		}
	}
	p.resumableHost = host
	p.resumableBar.SetVisible(host != "")
}

// installSessionName is the name of the session the resumable build is installed in.
const installSessionName = "install-resumable-tmux"

// offerTmuxInstall asks a host what it runs, then offers to install the resumable build
// of tmux there, saying how, and does it in a new session shown in the pane, where sudo
// can ask for a password.
func (w *Window) offerTmuxInstall(p *Pane, hostName string) {
	h := w.app.host(hostName)
	if h == nil {
		return
	}
	runAsync(w.app, func(ctx context.Context) (tmuxinstall.Host, error) {
		return tmuxinstall.Probe(ctx, tmuxinstall.Runner(hostRunner(h)))
	}, func(host tmuxinstall.Host, err error) {
		if err != nil {
			w.showError("Could not install tmux on "+hostName, err.Error())
			return
		}
		plan := tmuxinstall.Choose(host)
		if plan.Method == tmuxinstall.Unsupported {
			w.showInfo("The resumable build of tmux can't be installed on "+hostName,
				"It's built for Linux on x86-64 and ARM64. "+tmuxinstall.Project+" says how to build it.")
			return
		}
		if w.confirmTmuxInstall(hostName, plan) != gtk.RESPONSE_ACCEPT {
			return
		}
		if r := w.app.resumable[hostName]; r != nil {
			r.notNow = true
		}
		w.app.refreshAll()
		runAsync(w.app, func(ctx context.Context) (string, error) {
			return h.client.NewCommandSession(ctx, installSessionName, tmuxinstall.Argv(plan))
		}, func(id string, err error) {
			if err != nil {
				w.showError("Could not install tmux on "+hostName, err.Error())
				return
			}
			if p.closed {
				p = w.activePane
			}
			p.Show(sessionKey(hostName, id))
			p.Focus()
			h.requestPoll()
		})
	})
}

// confirmTmuxInstall asks whether to install the resumable build of tmux on a host as
// a plan says.
func (w *Window) confirmTmuxInstall(hostName string, plan tmuxinstall.Plan) gtk.ResponseType {
	where := "on " + hostName
	if hostName == LocalHost {
		where = "on this computer"
	}
	commands, sudoNote := "", ""
	for _, c := range plan.Commands {
		commands += "\n  " + c
		if strings.Contains(c, "sudo ") {
			sudoNote = ", where sudo asks for your password"
		}
	}
	dlg := gtk.MessageDialogNew(w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT,
		gtk.MESSAGE_QUESTION, gtk.BUTTONS_NONE, "%s", "Install the resumable build of tmux "+where+"?")
	defer dlg.Destroy()
	dlg.FormatSecondaryMarkup("%s", "It comes from "+html.EscapeString(plan.Source)+
		". These run in a new session"+sudoNote+":\n<tt>"+html.EscapeString(commands)+
		"</tt>\n\nThe tmux server running now keeps its sessions, and stays the old build until "+
		"it's started again: servers started after the install survive a crash.")
	_, _ = dlg.AddButton("_Cancel", gtk.RESPONSE_CANCEL)
	if btn, err := dlg.AddButton("_Install", gtk.RESPONSE_ACCEPT); err == nil {
		addClass(btn, "suggested-action")
	}
	dlg.SetDefaultResponse(gtk.RESPONSE_ACCEPT)
	return dlg.Run()
}
