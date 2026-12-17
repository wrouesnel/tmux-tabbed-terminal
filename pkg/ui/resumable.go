package ui

import (
	"context"
	"html"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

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
	// recheckUntil is when to stop asking again at every poll, until the server's
	// resumable: it's being switched to the resumable build.
	recheckUntil time.Time
}

// adoptRecheck is how long a host's asked at every poll whether its server's resumable
// once it's being switched: long enough for sudo to ask for a password.
const adoptRecheck = 5 * time.Minute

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
	if old != nil && !old.recheck && (old.status.Active || time.Now().After(old.recheckUntil)) {
		return
	}
	r := &hostResumable{}
	if old != nil {
		r.notNow, r.recheckUntil = old.notNow, old.recheckUntil
		if !old.checked && !old.recheck {
			// Still being asked.
			return
		}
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
	p.resumableInstall, _ = gtk.ButtonNewWithMnemonic("_Make Resumable…")
	bar.AddActionWidget(p.resumableInstall, gtk.RESPONSE_ACCEPT)
	p.resumableInstall.SetTooltipText("Install the resumable build of tmux on this host, " +
		"and switch its running server to it, keeping its sessions running")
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

// offerTmuxInstall makes a host's tmux server the resumable build. Where the build's
// installed, it offers to switch the running server to it; else it asks the host what it
// runs, then offers to install it, saying how, and to switch the running server once it
// is. Either runs in a new session shown in the pane, where sudo can ask for a password.
func (w *Window) offerTmuxInstall(p *Pane, hostName string) {
	h := w.app.host(hostName)
	if h == nil {
		return
	}
	type found struct {
		host     tmuxinstall.Host
		adoption tmux.Adoption
	}
	runAsync(w.app, func(ctx context.Context) (found, error) {
		adoption, err := h.client.CheckAdoption(ctx)
		if err != nil || (adoption.OK && !olderThanSafe(adoption)) || adoption.Code != "" {
			return found{adoption: adoption}, err
		}
		host, err := tmuxinstall.Probe(ctx, tmuxinstall.Runner(hostRunner(h)))
		return found{host: host, adoption: adoption}, err
	}, func(f found, err error) {
		title := "Could not make tmux resumable on " + hostName
		if err != nil {
			w.showError(title, err.Error())
			return
		}
		var plan tmuxinstall.Plan
		switch {
		case f.adoption.OK && !olderThanSafe(f.adoption):
			if !w.confirmAdopt(hostName, f.adoption) {
				return
			}
			plan = tmuxinstall.AdoptPlan(h.client.PathArgv())
		case f.adoption.Code == "already-resumable":
			w.app.recheckResumable(hostName, 0)
			return
		case f.adoption.Code != "":
			w.showInfo(title, adoptionRefusal(f.adoption))
			return
		default:
			plan = tmuxinstall.Choose(f.host)
			if plan.Method == tmuxinstall.Unsupported {
				w.showInfo("The resumable build of tmux can't be installed on "+hostName,
					"It's built for Linux on x86-64 and ARM64. "+tmuxinstall.Project+" says how to build it.")
				return
			}
			// A build too old to switch servers safely is upgraded first.
			install, adopt := w.confirmTmuxInstall(hostName, plan, olderThanSafe(f.adoption))
			if !install {
				return
			}
			if adopt {
				plan = tmuxinstall.WithAdopt(plan, h.client.PathArgv())
			}
		}
		if plan.Adopts() {
			h.watchAdoption()
		}
		w.app.recheckResumable(hostName, adoptRecheck)
		runAsync(w.app, func(ctx context.Context) (string, error) {
			return h.client.NewCommandSession(ctx, installSessionName, tmuxinstall.Argv(plan))
		}, func(id string, err error) {
			if err != nil {
				w.showError(title, err.Error())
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

// recheckResumable puts off a host's warning that its server doesn't survive a crash,
// and asks it again at every poll, for up to d, whether it does.
func (a *App) recheckResumable(hostName string, d time.Duration) {
	if r := a.resumable[hostName]; r != nil {
		r.notNow, r.recheck, r.recheckUntil = true, true, time.Now().Add(d)
	}
	a.refreshAll()
	if h := a.host(hostName); h != nil {
		h.requestPoll()
	}
}

// adoptionRefusal says why the installed resumable build can't switch a server.
func adoptionRefusal(a tmux.Adoption) string {
	why := map[string]string{
		"kernel-too-old":     "Its Linux is too old to hand a server's terminals over: it needs Linux 5.6 or later.",
		"version-too-old":    "Its server is tmux before 3.2, which can't be switched.",
		"other-user":         "Its server is another user's.",
		"helper-unavailable": "Only root can take over its server's terminals here, and there's no sudo to ask.",
	}[a.Code]
	if why == "" {
		why = "It says: " + a.Message
	}
	return why + "\n\nEnding its sessions, or running tmux kill-server there, and starting tmux again " +
		"starts the resumable build."
}

// confirmAdopt asks whether to switch a host's running tmux server to the resumable
// build installed there.
func (w *Window) confirmAdopt(hostName string, a tmux.Adoption) bool {
	where := "on " + hostName
	if hostName == LocalHost {
		where = "on this computer"
	}
	text := "Its " + plural(a.Sessions, "session", "sessions") + " and " + plural(a.Panes, "pane", "panes") +
		" move to the resumable build, with the programs running in them: nothing is restarted, and " +
		"panes here reconnect by themselves. It runs in a new session"
	if a.Helper {
		text += ", where sudo asks for your password: only root can take over the server's terminals here"
	}
	text += ".\n\nKey bindings added since the server started are dropped, as it reads its " +
		"configuration files again."
	if a.Lossy {
		text += " This server is tmux 3.2 or 3.3, which can't be paused: output written in the second " +
			"it's moved can be lost."
	}
	dlg := gtk.MessageDialogNew(w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT,
		gtk.MESSAGE_QUESTION, gtk.BUTTONS_NONE, "%s", "Switch the tmux server "+where+" to the resumable build?")
	defer dlg.Destroy()
	dlg.FormatSecondaryText("%s", text)
	_, _ = dlg.AddButton("_Cancel", gtk.RESPONSE_CANCEL)
	if btn, err := dlg.AddButton("_Switch", gtk.RESPONSE_ACCEPT); err == nil {
		addClass(btn, "suggested-action")
	}
	dlg.SetDefaultResponse(gtk.RESPONSE_ACCEPT)
	return dlg.Run() == gtk.RESPONSE_ACCEPT
}

// plural says n things.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// olderThanSafe reports whether adopt-server, which can switch the server, is of a
// resumable build too old to switch it safely: older builds can't switch servers with
// many panes, and can lose every program if the old server fails partway.
func olderThanSafe(a tmux.Adoption) bool {
	return a.OK && tmux.ResumableRevision(a.Version) < tmux.SafeAdoptRevision
}

// confirmTmuxInstall asks whether to install the resumable build of tmux on a host as
// a plan says, or upgrade the one there, too old to switch a server safely, and whether
// to switch the running server to it then.
func (w *Window) confirmTmuxInstall(hostName string, plan tmuxinstall.Plan, upgrade bool) (install, adopt bool) {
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
	question, intro := "Install the resumable build of tmux "+where+"?", "It comes from "
	if upgrade {
		question = "Upgrade the resumable build of tmux " + where + "?"
		intro = "The build installed there can't switch a running server safely: it can't switch one " +
			"with many panes, and can lose every program if the old server fails partway. " +
			tmuxinstall.Release + " can. It comes from "
	}
	dlg := gtk.MessageDialogNew(w.window, gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT,
		gtk.MESSAGE_QUESTION, gtk.BUTTONS_NONE, "%s", question)
	defer dlg.Destroy()
	dlg.FormatSecondaryMarkup("%s", html.EscapeString(intro+plan.Source)+
		". These run in a new session"+sudoNote+":\n<tt>"+html.EscapeString(commands)+
		"</tt>\n\nServers started after the install survive a crash. The one running now can be "+
		"switched to it too, keeping its sessions and the programs in them running. Until it is, "+
		"or it's started again, it stays the old build, and if that's before tmux 3.6, "+
		"<tt>tmux attach</tt> there can't attach to it.")
	// Only a build that switches servers safely is offered for it.
	safe := tmux.ResumableRevision(tmuxinstall.Release) >= tmux.SafeAdoptRevision
	adoptCheck, _ := gtk.CheckButtonNewWithMnemonic("_Then switch the running server to it")
	adoptCheck.SetActive(safe)
	adoptCheck.SetMarginStart(12)
	adoptCheck.SetMarginEnd(12)
	if area, err := dlg.GetMessageArea(); err == nil && safe {
		area.PackStart(adoptCheck, false, false, 0)
		adoptCheck.Show()
	}
	_, _ = dlg.AddButton("_Cancel", gtk.RESPONSE_CANCEL)
	label := "_Install"
	if upgrade {
		label = "_Upgrade"
	}
	if btn, err := dlg.AddButton(label, gtk.RESPONSE_ACCEPT); err == nil {
		addClass(btn, "suggested-action")
	}
	dlg.SetDefaultResponse(gtk.RESPONSE_ACCEPT)
	install = dlg.Run() == gtk.RESPONSE_ACCEPT
	return install, install && adoptCheck.GetActive()
}
