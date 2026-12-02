package ui

import (
	"fmt"
	"math"
	"sort"

	"github.com/gotk3/gotk3/gdk"
	"github.com/gotk3/gotk3/gtk"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/theme"
)

// schemeConfiguredID stands for schemeConfigured in the scheme menu, which can't have an
// empty ID.
const schemeConfiguredID = "configured"

// IDs of the tab bar positions in Preferences.
const (
	tabBarTop    = "top"
	tabBarBottom = "bottom"
)

const (
	prefsSpacing = 12
	prefsWidth   = 460
)

// preferences is the Preferences dialog. Every change applies straight away.
type preferences struct {
	app        *App
	dlg        *gtk.Dialog
	scheme     *gtk.ComboBoxText
	foreground *gtk.ColorButton
	background *gtk.ColorButton
	palette    *gtk.ComboBoxText
	systemFont *gtk.CheckButton
	font       *gtk.FontButton
	bold       *gtk.CheckButton
	tabBar     *gtk.ComboBoxText
	shelf      *gtk.ComboBoxText
	shell      *gtk.ComboBoxText
	systemTmux *gtk.CheckButton
	useAgent   *gtk.CheckButton
	// controlMode is whether hosts are polled through a tmux control client.
	controlMode *gtk.CheckButton
	// loading is set while the widgets are filled in, so their signals don't apply.
	loading bool
}

// showPreferences opens the Preferences dialog, or raises it if it's open.
func (a *App) showPreferences() {
	if a.prefs != nil {
		a.prefs.dlg.Present()
		return
	}
	p := newPreferences(a)
	a.prefs = p
	p.dlg.Connect("destroy", func() { a.prefs = nil })
	p.dlg.ShowAll()
	p.syncSensitivity()
}

func colorToRGBA(c theme.Color) *gdk.RGBA { return gdk.NewRGBA(c.R, c.G, c.B, 1) }

// rgbaToHex formats a color button's color for the preferences file.
func rgbaToHex(c *gdk.RGBA) string {
	f := c.Floats()
	b := func(v float64) int { return int(math.Round(v * 255)) } //nolint:mnd // 8-bit channel
	return fmt.Sprintf("#%02x%02x%02x", b(f[0]), b(f[1]), b(f[2]))
}

// prefsLabel is a row label of the dialog.
func prefsLabel(text string) *gtk.Label {
	l, _ := gtk.LabelNew(text)
	l.SetXAlign(1)
	addClass(l, "dim-label")
	return l
}

func newPreferences(a *App) *preferences {
	p := &preferences{app: a, loading: true}
	defer func() { p.loading = false }()
	prefs := a.state.Appearance

	p.dlg, _ = gtk.DialogNew()
	p.dlg.SetTitle("Preferences")
	p.dlg.SetDefaultSize(prefsWidth, -1)
	if w := a.activeWindow(); w != nil {
		p.dlg.SetTransientFor(w.window)
	}
	_, _ = p.dlg.AddButton("_Close", gtk.RESPONSE_CLOSE)
	p.dlg.Connect("response", func() { p.dlg.Destroy() })

	grid, _ := gtk.GridNew()
	grid.SetRowSpacing(prefsSpacing / 2) //nolint:mnd // half spacing between rows
	grid.SetColumnSpacing(prefsSpacing)
	grid.SetMarginStart(prefsSpacing * 2) //nolint:mnd // dialog margins
	grid.SetMarginEnd(prefsSpacing * 2)   //nolint:mnd
	grid.SetMarginTop(prefsSpacing * 2)   //nolint:mnd
	grid.SetMarginBottom(prefsSpacing)
	row := 0
	add := func(label string, widget gtk.IWidget) {
		grid.Attach(prefsLabel(label), 0, row, 1, 1)
		grid.Attach(widget, 1, row, 1, 1)
		row++
	}

	// Colors.
	p.scheme, _ = gtk.ComboBoxTextNew()
	p.scheme.SetHExpand(true)
	defaultLabel := "Default (configuration file)"
	if a.cfg.Appearance.UseGnomeTerminalProfile {
		defaultLabel = "Default (GNOME Terminal's default profile)"
	}
	p.scheme.Append(schemeConfiguredID, defaultLabel)
	profiles, _ := gnomeTerminalProfiles()
	for _, prof := range profiles {
		p.scheme.Append(schemeProfilePrefix+prof.UUID, "GNOME Terminal: "+prof.Name)
	}
	p.scheme.Append(schemeTheme, "GTK theme")
	for _, s := range theme.Schemes {
		p.scheme.Append(s.ID, s.Name)
	}
	p.scheme.Append(schemeCustom, "Custom")
	active := prefs.Scheme
	if active == schemeConfigured {
		active = schemeConfiguredID
	}
	if !p.scheme.SetActiveID(active) {
		p.scheme.SetActiveID(schemeConfiguredID)
	}
	p.scheme.Connect("changed", func() {
		if p.scheme.GetActiveID() == schemeCustom && !p.loading {
			// Start a custom scheme from the colors in use.
			p.loadCurrentColors()
		}
		p.apply()
	})
	add("Colors", p.scheme)

	fg, bg := a.appearance.Foreground, a.appearance.Background
	if a.appearance.UseThemeColors {
		if probe, err := gtk.LabelNew(""); err == nil {
			fg, bg = themeColors(&probe.Widget)
		}
	}
	p.foreground, _ = gtk.ColorButtonNewWithRGBA(colorToRGBA(fg))
	p.background, _ = gtk.ColorButtonNewWithRGBA(colorToRGBA(bg))
	if c, err := theme.ParseColor(prefs.Foreground); err == nil {
		p.foreground.SetRGBA(colorToRGBA(c))
	}
	if c, err := theme.ParseColor(prefs.Background); err == nil {
		p.background.SetRGBA(colorToRGBA(c))
	}
	p.foreground.Connect("color-set", p.apply)
	p.background.Connect("color-set", p.apply)
	colors, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, prefsSpacing/2) //nolint:mnd // half spacing
	fgLabel, _ := gtk.LabelNew("Text")
	bgLabel, _ := gtk.LabelNew("Background")
	colors.PackStart(fgLabel, false, false, 0)
	colors.PackStart(p.foreground, false, false, 0)
	colors.PackStart(bgLabel, false, false, prefsSpacing/2) //nolint:mnd
	colors.PackStart(p.background, false, false, 0)
	add("Custom colors", colors)

	p.palette, _ = gtk.ComboBoxTextNew()
	names := make([]string, 0, len(theme.Palettes))
	for name := range theme.Palettes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p.palette.Append(name, name)
	}
	if !p.palette.SetActiveID(prefs.Palette) {
		p.palette.SetActiveID(theme.DefaultPalette)
	}
	p.palette.Connect("changed", p.apply)
	add("Custom palette", p.palette)

	// Font.
	p.systemFont, _ = gtk.CheckButtonNewWithLabel("Use the system monospace font")
	p.systemFont.SetActive(prefs.UseSystemFont == nil || *prefs.UseSystemFont)
	p.systemFont.Connect("toggled", func() {
		p.syncSensitivity()
		p.apply()
	})
	add("Font", p.systemFont)
	p.font, _ = gtk.FontButtonNewWithFont(a.appearance.Font)
	p.font.Connect("font-set", p.apply)
	add("", p.font)

	p.bold, _ = gtk.CheckButtonNewWithLabel("Show bold text in bright colors")
	p.bold.SetActive(a.appearance.BoldIsBright)
	p.bold.Connect("toggled", p.apply)
	add("Text", p.bold)

	// Layout. Not an appearance preference: it's kept with the other window layout.
	p.tabBar, _ = gtk.ComboBoxTextNew()
	p.tabBar.Append(tabBarTop, "At the top")
	p.tabBar.Append(tabBarBottom, "At the bottom")
	if a.tabsBottom {
		p.tabBar.SetActiveID(tabBarBottom)
	} else {
		p.tabBar.SetActiveID(tabBarTop)
	}
	p.tabBar.Connect("changed", func() {
		if !p.loading {
			a.setTabsBottom(p.tabBar.GetActiveID() == tabBarBottom)
		}
	})
	add("Window tabs", p.tabBar)

	p.shelf, _ = gtk.ComboBoxTextNew()
	p.shelf.Append(shelfShowNewFiles, "Pop up when a file is mentioned")
	p.shelf.Append(shelfShowAlways, "Always show, even when empty")
	p.shelf.Append(shelfShowNever, "Never pop up: show with its button")
	p.shelf.SetActiveID(a.shelfShow())
	p.shelf.SetTooltipText("The file shelf lists the images, markdown and HTML files the session mentions. " +
		"Its title bar button, or Ctrl+Shift+I, shows or hides it, and it stays that way from session " +
		"to session, but when it pops up for a newly mentioned file.")
	p.shelf.Connect("changed", func() {
		if !p.loading {
			a.setShelfShow(p.shelf.GetActiveID())
		}
	})
	add("File shelf", p.shelf)

	// The ssh configuration, which hosts are listed from and connected with.
	sshFile, _ := gtk.FileChooserButtonNew("SSH Configuration File", gtk.FILE_CHOOSER_ACTION_OPEN)
	sshFile.SetHExpand(true)
	// ~/.ssh is hidden. gotk3 has no setter for the property.
	_ = sshFile.SetProperty("show-hidden", true)
	sshFile.SetTooltipText("The ssh client configuration remote hosts are reached with, as with ssh -F, " +
		"and which Add Host lists this machine's hosts from")
	_ = sshFile.SetFilename(a.sshHostsFile())
	sshDefault, _ := gtk.ButtonNewWithLabel("Default")
	sshDefault.SetTooltipText("Use ~/.ssh/config, with the system's configuration, as ssh does on its own")
	sshDefault.SetSensitive(a.sshConfigFile() != "")
	sshFile.Connect("file-set", func() {
		if p.loading {
			return
		}
		a.setSSHConfigFile(sshFile.GetFilename())
		sshDefault.SetSensitive(true)
	})
	sshDefault.Connect("clicked", func() {
		a.setSSHConfigFile("")
		_ = sshFile.SetFilename(a.sshHostsFile())
		sshDefault.SetSensitive(false)
	})
	sshRow, _ := gtk.BoxNew(gtk.ORIENTATION_HORIZONTAL, prefsSpacing/2) //nolint:mnd // half spacing
	sshRow.PackStart(sshFile, true, true, 0)
	sshRow.PackStart(sshDefault, false, false, 0)
	add("SSH config", sshRow)
	sshHint, _ := gtk.LabelNew("Remote hosts use it from their next connection. Another file than " +
		"~/.ssh/config replaces the system's ssh configuration too, as ssh -F does.")
	sshHint.SetLineWrap(true)
	sshHint.SetXAlign(0)
	sshHint.SetMaxWidthChars(50) //nolint:mnd // a readable line
	addClass(sshHint, "dim-label")
	add("", sshHint)

	// Windows always needs the agent: its ssh can't share a connection between commands.
	if !noConnectionSharing() {
		p.useAgent, _ = gtk.CheckButtonNewWithLabel("Reach remote hosts through the agent (after restarting)")
		p.useAgent.SetActive(a.useAgent())
		p.useAgent.SetTooltipText("Run the application's agent on each remote host, over one ssh " +
			"connection which carries its commands and previews, rather than sharing a connection " +
			"with ssh's ControlMaster.")
		if a.agents() == nil {
			p.useAgent.SetSensitive(false)
			p.useAgent.SetTooltipText("No agents are installed with this application.")
		}
		p.useAgent.Connect("toggled", func() {
			if !p.loading {
				a.setUseAgent(p.useAgent.GetActive())
			}
		})
		add("Agent", p.useAgent)
	}

	// tmux. Not appearance preferences either.
	p.shell, _ = gtk.ComboBoxTextNewWithEntry()
	for _, shell := range shellChoices() {
		p.shell.AppendText(shell)
	}
	if entry, err := p.shell.GetEntry(); err == nil {
		placeholder := "tmux's default-shell"
		if fallback := a.fallbackShell(); fallback != "" {
			placeholder = fallback
		}
		entry.SetPlaceholderText(placeholder)
		entry.SetText(a.chosenShell())
	}
	p.shell.SetTooltipText("The program new sessions, windows and panes on this machine run. " +
		"Leave it empty for the default.")
	p.shell.Connect("changed", func() {
		if !p.loading {
			a.setDefaultShell(p.shell.GetActiveText())
		}
	})
	add("Shell", p.shell)

	if bundledTmux() != "" {
		p.systemTmux, _ = gtk.CheckButtonNewWithLabel("Use the system tmux (after restarting)")
		p.systemTmux.SetActive(a.useSystemTmux())
		p.systemTmux.SetTooltipText("Run the tmux in PATH, such as MSYS2's, rather than the one " +
			"installed with this application.")
		p.systemTmux.Connect("toggled", func() {
			if !p.loading {
				a.setUseSystemTmux(p.systemTmux.GetActive())
			}
		})
		add("tmux", p.systemTmux)
	}

	p.controlMode, _ = gtk.CheckButtonNewWithLabel("Poll tmux through a control client")
	p.controlMode.SetActive(a.controlMode())
	p.controlMode.SetTooltipText("Keep a tmux control client (tmux -C) running for each host, and " +
		"read its sessions through it, rather than starting tmux, or ssh, several times a second. " +
		"It needs tmux 3.2 or later: older ones are polled the other way. tmux counts it as a " +
		"client of one of the sessions, which runs client-attached hooks.")
	p.controlMode.Connect("toggled", func() {
		if !p.loading {
			a.setControlMode(p.controlMode.GetActive())
		}
	})
	add("Polling", p.controlMode)
	p.addAttention(add)

	hint, _ := gtk.LabelNew("Changes apply to every terminal straight away. A GNOME Terminal profile " +
		"is followed as it's edited in GNOME Terminal.")
	hint.SetLineWrap(true)
	hint.SetXAlign(0)
	hint.SetMarginTop(prefsSpacing)
	addClass(hint, "dim-label")
	grid.Attach(hint, 0, row, 2, 1) //nolint:mnd // both columns

	content, _ := p.dlg.GetContentArea()
	content.PackStart(grid, true, true, 0)
	return p
}

// addAttention adds the choices for sessions that ask for attention.
func (p *preferences) addAttention(add func(string, gtk.IWidget)) {
	a := p.app
	cfg := a.attention()
	prefs := a.state.Attention
	box, _ := gtk.BoxNew(gtk.ORIENTATION_VERTICAL, 0)
	check := func(label, tooltip string, on bool, set func(*AttentionPrefs, *bool)) {
		b, _ := gtk.CheckButtonNewWithLabel(label)
		b.SetActive(on)
		b.SetTooltipText(tooltip)
		b.Connect("toggled", func() {
			if p.loading {
				return
			}
			v := b.GetActive()
			set(&prefs, &v)
			a.setAttentionPrefs(prefs)
		})
		box.PackStart(b, false, false, 0)
	}
	check("List them at the top", "List sessions that ask for attention under Needs attention, above every host.",
		cfg.MoveToTop, func(p *AttentionPrefs, v *bool) { p.MoveToTop = v })
	check("Highlight them", "Mark them in the session list, and on their panes.",
		cfg.Highlight, func(p *AttentionPrefs, v *bool) { p.Highlight = v })
	check("Say so in the title bar", "Say how many sessions need attention in the title bar.",
		cfg.TitleBar, func(p *AttentionPrefs, v *bool) { p.TitleBar = v })
	check("Count a bell as asking", "Take a bell rung in a session as asking for attention too.",
		cfg.Bell, func(p *AttentionPrefs, v *bool) { p.Bell = v })
	check("Notify while away", "Send a desktop notification for each new request while no window is focused.",
		cfg.Notify, func(p *AttentionPrefs, v *bool) { p.Notify = v })
	check("Offer Claude Code's hooks", "Offer to set up Claude Code's hooks on a host it's seen running on, "+
		"and in each host's menu. Off, they're never offered.",
		cfg.ClaudeHooks, func(p *AttentionPrefs, v *bool) { p.ClaudeHooks = v })
	box.SetTooltipText("A program asks for attention by setting the tmux option @ttt-attention on its " +
		"window, as a Claude Code hook can. See the README.")
	add("Attention", box)

	clearAt, _ := gtk.ComboBoxTextNew()
	clearAt.Append(clearOnTyping, "When I type in the session")
	clearAt.Append(clearOnViewing, "When I look at the session")
	clearAt.SetActiveID(cfg.Clear)
	clearAt.SetTooltipText("When a session's request for attention is taken back. The program can take it " +
		"back too, and the ✕ on its pane always does.")
	clearAt.Connect("changed", func() {
		if p.loading {
			return
		}
		v := clearAt.GetActiveID()
		prefs.Clear = &v
		a.setAttentionPrefs(prefs)
	})
	add("Clear a request", clearAt)
}

// loadCurrentColors sets the custom color buttons to the colors in use.
func (p *preferences) loadCurrentColors() {
	app := p.app.appearance
	fg, bg := app.Foreground, app.Background
	if app.UseThemeColors {
		if probe, err := gtk.LabelNew(""); err == nil {
			fg, bg = themeColors(&probe.Widget)
		}
	}
	p.foreground.SetRGBA(colorToRGBA(fg))
	p.background.SetRGBA(colorToRGBA(bg))
}

// syncSensitivity enables the controls which apply to the current choices.
func (p *preferences) syncSensitivity() {
	custom := p.scheme.GetActiveID() == schemeCustom
	p.foreground.SetSensitive(custom)
	p.background.SetSensitive(custom)
	p.palette.SetSensitive(custom)
	p.font.SetSensitive(!p.systemFont.GetActive())
}

// apply turns the dialog's state into appearance preferences and applies them.
func (p *preferences) apply() {
	if p.loading {
		return
	}
	p.syncSensitivity()
	scheme := p.scheme.GetActiveID()
	if scheme == schemeConfiguredID {
		scheme = schemeConfigured
	}
	systemFont := p.systemFont.GetActive()
	bold := p.bold.GetActive()
	prefs := AppearancePrefs{
		Scheme:        scheme,
		Font:          p.font.GetFont(),
		UseSystemFont: &systemFont,
		BoldIsBright:  &bold,
	}
	if scheme == schemeCustom {
		prefs.Foreground = rgbaToHex(p.foreground.GetRGBA())
		prefs.Background = rgbaToHex(p.background.GetRGBA())
		prefs.Palette = p.palette.GetActiveID()
	}
	p.app.setAppearancePrefs(prefs)
}
