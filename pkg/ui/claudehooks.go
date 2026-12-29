package ui

import (
	"context"
	"fmt"
	"html"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/gotk3/gotk3/gtk"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/claudehooks"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

// hooksState is what's known of a host's Claude Code hooks.
type hooksState int

const (
	hooksChecking hooksState = iota
	hooksMissing
	hooksInstalled
	hooksFailed
)

// hostHooks is what's known of a host's Claude Code hooks, once Claude was seen running
// there or they were looked at, and whether the offer to set them up was put off.
type hostHooks struct {
	state  hooksState
	notNow bool
	// outdated is set when only some of the hooks are there, as an earlier version added.
	outdated bool
}

// claudeProgram is the program name Claude Code runs as.
const claudeProgram = "claude"

// runsClaude reports whether a session has Claude Code running in one of its windows.
func runsClaude(s *tmux.Session) bool {
	for i := range s.Windows {
		if s.Windows[i].Command == claudeProgram {
			return true
		}
	}
	return false
}

// noticeClaude looks at a host's hooks the first time Claude Code is seen running there,
// unless the user said not to offer them for the host, so a pane can offer to set them up.
func (a *App) noticeClaude(h *Host, snap *tmux.Snapshot) {
	if a.claudeHooks[h.Name] != nil || !hooksSupported(h) || !a.attention().ClaudeHooks {
		return
	}
	found := false
	for _, s := range snap.Sessions {
		if runsClaude(s) {
			found = true
			break
		}
	}
	if !found || slices.Contains(a.state.ClaudeHooksDeclined, h.Name) {
		return
	}
	hh := &hostHooks{state: hooksChecking}
	a.claudeHooks[h.Name] = hh
	runAsync(a, func(ctx context.Context) (claudehooks.Status, error) {
		s, err := claudehooks.Read(ctx, hostRunner(h))
		if err != nil {
			return claudehooks.Status{}, err
		}
		return claudehooks.Check(s)
	}, func(st claudehooks.Status, err error) {
		switch {
		case err != nil:
			hh.state = hooksFailed
		case st.Installed:
			hh.state = hooksInstalled
		default:
			hh.state, hh.outdated = hooksMissing, st.Outdated
			a.refreshAll()
		}
	})
}

// hooksSupported reports whether Claude Code's hooks can be set up on a host: anywhere
// but this computer when it's Windows, which has no shell to run them.
func hooksSupported(h *Host) bool {
	return !h.Local() || runtime.GOOS != "windows"
}

// hostRunner runs commands on a host for claudehooks: over its connection, or here.
func hostRunner(h *Host) claudehooks.Runner {
	if h.client.SSH != nil {
		return func(ctx context.Context, stdin io.Reader, stdout io.Writer, argv ...string) error {
			return h.client.SSH.Pipe(ctx, stdin, stdout, argv...)
		}
	}
	return func(ctx context.Context, stdin io.Reader, stdout io.Writer, argv ...string) error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // our own scripts
		var stderr strings.Builder
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
}

// hooksOfferFor returns the host a pane is to offer Claude Code's hooks for, or "": the
// host of the pane's session, if Claude runs in it, the host has no hooks of ours, the
// offer wasn't put off or declined, and no pane before it in offered offers them.
func (w *Window) hooksOfferFor(p *Pane, offered map[string]bool) string {
	if !p.running || p.file != nil || !w.app.attention().ClaudeHooks {
		return ""
	}
	h, s := w.app.lookup(p.SessionKey())
	if s == nil || offered[h.Name] {
		return ""
	}
	hh := w.app.claudeHooks[h.Name]
	if hh == nil || hh.state != hooksMissing || hh.notNow || !runsClaude(s) ||
		slices.Contains(w.app.state.ClaudeHooksDeclined, h.Name) {
		return ""
	}
	offered[h.Name] = true
	return h.Name
}

// newHooksBar makes a pane's bar offering to set up Claude Code's hooks.
func newHooksBar(p *Pane) *gtk.InfoBar {
	bar, _ := gtk.InfoBarNew()
	bar.SetMessageType(gtk.MESSAGE_QUESTION)
	addClass(bar, "ttt-hooks-offer")
	p.hooksLabel, _ = gtk.LabelNew("")
	p.hooksLabel.SetXAlign(0)
	p.hooksLabel.SetLineWrap(true)
	content, _ := bar.GetContentArea()
	content.PackStart(p.hooksLabel, true, true, 0)
	p.hooksSetUp, _ = gtk.ButtonNewWithMnemonic("_Set Up…")
	bar.AddActionWidget(p.hooksSetUp, gtk.RESPONSE_ACCEPT)
	bar.AddButton("_Not Now", gtk.RESPONSE_CANCEL)
	bar.AddButton("_Don't Ask Again", gtk.RESPONSE_REJECT)
	bar.Connect("response", func(_ *gtk.InfoBar, response gtk.ResponseType) {
		a, host := p.win.app, p.hooksHost
		if host == "" {
			return
		}
		switch response {
		case gtk.RESPONSE_ACCEPT:
			p.win.claudeHooksDialog(host)
			return
		case gtk.RESPONSE_REJECT:
			if !slices.Contains(a.state.ClaudeHooksDeclined, host) {
				a.state.ClaudeHooksDeclined = append(a.state.ClaudeHooksDeclined, host)
				a.saveState()
			}
		default:
			if hh := a.claudeHooks[host]; hh != nil {
				hh.notNow = true
			}
		}
		a.refreshAll()
	})
	bar.ShowAll()
	bar.SetNoShowAll(true)
	bar.Hide()
	return bar
}

// showHooksOffer shows the pane's offer to set up Claude Code's hooks on a host, or hides
// it for "".
func (p *Pane) showHooksOffer(host string) {
	if host == p.hooksHost {
		return
	}
	p.hooksHost = host
	if host != "" {
		where := "on " + html.EscapeString(host)
		if host == LocalHost {
			where = "on this computer"
		}
		hh := p.win.app.claudeHooks[host]
		outdated := hh != nil && hh.outdated
		p.hooksSetUp.SetLabel(map[bool]string{false: "_Set Up…", true: "_Update…"}[outdated])
		if outdated {
			p.hooksLabel.SetMarkup("<b>Claude Code's hooks " + where + " are out of date.</b>\n" +
				"Update them, so Claude knows it can put things on your clipboard?")
		} else {
			p.hooksLabel.SetMarkup("<b>Claude Code is running " + where + ".</b>\n" +
				"Add its hooks, so it can say here when it needs you, and use your clipboard?")
		}
	}
	p.hooksBar.SetVisible(host != "")
}

// hooksRead is a host's settings file, read, and its hooks.
type hooksRead struct {
	settings claudehooks.Settings
	status   claudehooks.Status
}

// claudeHooksDialog shows whether a host has Claude Code's hooks, and offers to add them,
// or take them out.
func (w *Window) claudeHooksDialog(name string) {
	h := w.app.host(name)
	if h == nil || !w.app.attention().ClaudeHooks {
		return
	}
	title := "Could not set up Claude Code's hooks on " + name
	switch {
	case !hooksSupported(h):
		w.showInfo("Claude Code's hooks aren't set up on Windows",
			"They run shell commands, which this computer has no shell for. Set them up on the hosts Claude runs on.")
		return
	case h.err != nil:
		w.showError(title, "It can't be reached: "+h.err.Error())
		return
	}
	run := hostRunner(h)
	runAsync(w.app, func(ctx context.Context) (hooksRead, error) {
		s, err := claudehooks.Read(ctx, run)
		if err != nil {
			return hooksRead{}, err
		}
		st, err := claudehooks.Check(s)
		if err != nil {
			return hooksRead{}, fmt.Errorf("~/.claude/settings.json there %w. It's left as it is", err)
		}
		return hooksRead{s, st}, nil
	}, func(r hooksRead, err error) {
		if err != nil {
			w.showError(title, err.Error())
			return
		}
		w.app.setHooksState(name, r.status)
		change := claudehooks.Add
		switch w.askClaudeHooks(name, r) {
		case gtk.RESPONSE_ACCEPT:
		case gtk.RESPONSE_REJECT:
			change, title = claudehooks.Remove, "Could not remove Claude Code's hooks from "+name
		default:
			return
		}
		data, err := change(r.settings)
		if err != nil {
			w.showError(title, err.Error())
			return
		}
		adding := !r.status.Installed
		agents := w.app.agents()
		runAsync(w.app, func(ctx context.Context) (error, error) {
			if err := claudehooks.Write(ctx, run, r.settings, data); err != nil {
				return nil, err
			}
			if !adding || h.Local() || agents == nil {
				return nil, nil
			}
			// Without the application's agent running there, the host has no attention
			// command: the hooks would set the option themselves, without Claude's message.
			_, err := claudehooks.EnsureCommand(ctx, run, agents.Gzipped)
			return err, nil
		}, func(commandErr error, err error) {
			if err != nil {
				w.showError(title, err.Error())
				return
			}
			if commandErr != nil {
				w.showError("Claude Code's hooks on "+name+" can't show Claude's messages",
					"They were added, but the attention command couldn't be installed there, so they'll say "+
						"only that Claude needs your attention: "+commandErr.Error())
			}
			w.app.setHooksState(name, claudehooks.Status{Installed: !r.status.Installed})
			if r.status.Installed {
				// Taken out on purpose: not offered again this run.
				w.app.claudeHooks[name].notNow = true
				w.app.refreshAll()
			}
		})
	})
}

// setHooksState notes whether a host has Claude Code's hooks, and shows it.
func (a *App) setHooksState(host string, st claudehooks.Status) {
	hh := a.claudeHooks[host]
	if hh == nil {
		hh = &hostHooks{}
		a.claudeHooks[host] = hh
	}
	hh.state, hh.outdated = hooksMissing, st.Outdated
	if st.Installed {
		hh.state = hooksInstalled
	}
	a.refreshAll()
}

// askClaudeHooks asks whether to add Claude Code's hooks to a host, or, where they are,
// whether to take them out. It returns RESPONSE_ACCEPT to add them, RESPONSE_REJECT to
// take them out, or another response for neither.
func (w *Window) askClaudeHooks(host string, r hooksRead) gtk.ResponseType {
	installed := r.status.Installed
	addLabel := "_Add Hooks"
	if r.status.Outdated {
		addLabel = "_Update Hooks"
	}
	buttons := [][]interface{}{{"_Cancel", gtk.RESPONSE_CANCEL}, {addLabel, gtk.RESPONSE_ACCEPT}}
	if installed {
		buttons = [][]interface{}{{"_Close", gtk.RESPONSE_CANCEL}}
	}
	title := "Claude Code Hooks on " + host
	if host == LocalHost {
		title = "Claude Code Hooks on This Computer"
	}
	dlg, err := gtk.DialogNewWithButtons(title, w.window,
		gtk.DIALOG_MODAL|gtk.DIALOG_DESTROY_WITH_PARENT|gtk.DIALOG_USE_HEADER_BAR, buttons...)
	if err != nil {
		return gtk.RESPONSE_CANCEL
	}
	defer dlg.Destroy()
	if btn, err := dlg.GetWidgetForResponse(gtk.RESPONSE_ACCEPT); err == nil && !installed {
		addClass(btn.ToWidget(), "suggested-action")
		dlg.SetDefaultResponse(gtk.RESPONSE_ACCEPT)
	}
	box, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, paneSpacing)
	label := func(text string, dim bool) *gtk.Label {
		l, _ := gtk.LabelNew("")
		l.SetMarkup(text)
		l.SetXAlign(0)
		l.SetLineWrap(true)
		l.SetMaxWidthChars(hooksDialogWidth)
		// Wrapped text is otherwise sized for its narrowest, and the dialog made too tall.
		l.SetWidthChars(hooksDialogWidth)
		if dim {
			addClass(l, "dim-label")
		}
		box.PackStart(l, false, false, 0)
		return l
	}
	esc := html.EscapeString(host)
	if host == LocalHost {
		esc = "this computer"
	}
	if installed {
		label("<b>Claude Code on "+esc+" can ask for attention, and use your clipboard.</b>", false)
		label("Its hooks run the attention command in ~/.cache/tmux-tabbed-terminal/agent, which this "+
			"application put there with them. Where it's missing, they set the tmux option themselves, "+
			"without Claude's message. In tmux, another tells Claude it can copy to your clipboard through tmux's "+
			"paste buffers, which this application puts there.", true)
		remove, _ := gtk.ButtonNewWithMnemonic("_Remove Hooks")
		addClass(remove, "destructive-action")
		remove.SetHAlign(gtk.ALIGN_END)
		remove.Connect("clicked", func() { dlg.Response(gtk.RESPONSE_REJECT) })
		box.PackStart(remove, false, false, 0)
	} else {
		switch {
		case r.status.Outdated:
			label("Claude Code's hooks on "+esc+" are from an earlier version of this application. Updating "+
				"them adds the one that tells Claude how to put text and files on your clipboard.", false)
		case r.settings.Dir:
			label("Hooks let Claude Code on "+esc+" tell this window when it's waiting for you. Its sessions are "+
				"then listed under <b>Needs attention</b>, with Claude's own message.", false)
		default:
			label("There's no ~/.claude on "+esc+", so Claude Code hasn't run there yet. The hooks can go in a new "+
				"settings file, ready for when it does.", false)
		}
		grid, _ := gtk.GridNew()
		grid.SetColumnSpacing(paneSpacing * 2) //nolint:mnd // a wider gap between the columns
		grid.SetRowSpacing(paneSpacing / 2)    //nolint:mnd // rows closer than paragraphs
		for i, row := range [][2]string{
			{"When Claude asks", "Permission, a question, or waiting for your next prompt: the session asks for attention"},
			{"When you send a prompt", "The request is taken back"},
			{"When a session starts", "In tmux, Claude is told how to put text and files, such as images, on your desktop clipboard"},
		} {
			k, _ := gtk.LabelNew("")
			k.SetMarkup("<b>" + row[0] + "</b>")
			k.SetXAlign(0)
			k.SetVAlign(gtk.ALIGN_START)
			v, _ := gtk.LabelNew(row[1])
			v.SetXAlign(0)
			v.SetLineWrap(true)
			v.SetMaxWidthChars(hooksDialogWidth * 2 / 3) //nolint:mnd // beside the first column
			v.SetWidthChars(hooksDialogWidth * 2 / 3)    //nolint:mnd // as above
			grid.Attach(k, 0, i, 1, 1)
			grid.Attach(v, 1, i, 1, 1)
		}
		box.PackStart(grid, false, false, 0)
		expander, _ := gtk.ExpanderNew("The change to ~/.claude/settings.json")
		preview, _ := gtk.LabelNew("")
		preview.SetMarkup("<tt>" + html.EscapeString(hooksPreview(r.status.Others)) + "</tt>")
		preview.SetXAlign(0)
		preview.SetSelectable(true)
		scroll, _ := gtk.ScrolledWindowNew(nil, nil)
		scroll.SetPolicy(gtk.POLICY_AUTOMATIC, gtk.POLICY_AUTOMATIC)
		scroll.SetSizeRequest(-1, hooksPreviewHeight)
		scroll.Add(preview)
		expander.Add(scroll)
		box.PackStart(expander, false, false, 0)
		label("Only these are added: the file's other settings and hooks stay as they are, and the old file is "+
			"kept as settings.json.ttt-backup. Claude sessions already running pick the hooks up when they're "+
			"restarted.", true)
	}
	content, _ := dlg.GetContentArea()
	content.PackStart(padded(box), true, true, 0)
	dlg.ShowAll()
	return dlg.Run()
}

// hooksPreviewHeight is how tall, in pixels, the preview of the change is: the rest
// scrolls.
const hooksPreviewHeight = 220

// hooksDialogWidth is how wide, in characters, the hooks dialog's text runs.
const hooksDialogWidth = 64

// hooksPreview is the change adding the hooks makes, for showing: the hooks added, after
// any of the file's own.
func hooksPreview(others int) string {
	var b strings.Builder
	b.WriteString(`  "hooks": {` + "\n")
	if others > 0 {
		noun := "hooks"
		if others == 1 {
			noun = "hook"
		}
		fmt.Fprintf(&b, "    … its own %d %s, kept …\n", others, noun)
	}
	for _, line := range strings.Split(claudehooks.Preview(), "\n") {
		b.WriteString("+   " + line + "\n")
	}
	b.WriteString("  }")
	return b.String()
}
