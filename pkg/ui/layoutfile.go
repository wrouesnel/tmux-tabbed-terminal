package ui

import (
	"os"
	"path/filepath"
	"time"

	"github.com/gotk3/gotk3/gtk"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"go.yaml.in/yaml/v4"

	"github.com/wrouesnel/tmux-tabbed-terminal/version"
)

// A layout file holds windows, with their pages and splits and the sessions in them by
// host and name, as the application saves them to open again at the next start, to keep
// or pass on. Opening one opens its windows beside those open. "local" in it is the
// computer opening it.

const (
	// layoutKind marks a layout file.
	layoutKind = "tmux-tabbed-terminal layout"
	// layoutVersion is the version of the layout files written, and the newest read.
	layoutVersion = 1
	// openedLayoutOffset is how far, in pixels, an opened layout's windows are moved down
	// and right.
	openedLayoutOffset = 48
)

// layoutFile is a layout file's contents. A file without its kind and version, such as
// the state file, is read for its windows too.
type layoutFile struct {
	Kind    string           `yaml:"kind,omitempty"`
	Version int              `yaml:"version,omitempty"`
	Windows []restoredWindow `yaml:"windows"`
}

// writeLayout writes windows to a layout file.
func writeLayout(path string, windows []restoredWindow) error {
	data, err := yaml.Marshal(layoutFile{Kind: layoutKind, Version: layoutVersion, Windows: windows})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600) //nolint:mnd // owner only: it names hosts and sessions
}

// readLayout reads the windows of a layout file.
func readLayout(path string) ([]restoredWindow, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f layoutFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, errors.Wrap(err, "it isn't a layout file")
	}
	switch {
	case f.Kind != "" && f.Kind != layoutKind:
		return nil, errors.Errorf("it's a “%s” file, not a layout", f.Kind)
	case f.Version > layoutVersion:
		return nil, errors.Errorf("it was saved by a newer version of %s, with layout version %d; "+
			"this one reads up to version %d", version.Name, f.Version, layoutVersion)
	case len(f.Windows) == 0:
		return nil, errors.New("it has no windows in it")
	}
	return f.Windows, nil
}

// layoutFilter is the file chooser filter for layout files.
func layoutFilter() *gtk.FileFilter {
	filter, _ := gtk.FileFilterNew()
	filter.SetName("Layouts (*.yml, *.yaml)")
	filter.AddPattern("*.yml")
	filter.AddPattern("*.yaml")
	return filter
}

// layoutDir is where layouts are saved: the saved layout, and those saved as files, to
// begin with.
func layoutDir() string {
	return filepath.Join(userDir("XDG_DATA_HOME", ".local", "share"), version.Name, "layouts")
}

// savedLayoutPath is the saved layout, which Save Layout writes without asking where.
func savedLayoutPath() string {
	return filepath.Join(layoutDir(), "saved.yml")
}

// SaveLayout saves the open windows, with their pages, splits and sessions, as the saved
// layout, replacing the one saved before.
func (w *Window) SaveLayout() {
	if err := os.MkdirAll(layoutDir(), 0o700); err != nil { //nolint:mnd // owner only
		w.showError("Could not save the layout", err.Error())
		return
	}
	w.saveLayoutTo(savedLayoutPath())
}

// SaveLayoutAs saves the open windows, with their pages, splits and sessions, to a file
// the user chooses.
func (w *Window) SaveLayoutAs() {
	dlg, err := gtk.FileChooserNativeDialogNew("Save Layout", w.window, gtk.FILE_CHOOSER_ACTION_SAVE,
		"_Save", "_Cancel")
	if err != nil {
		return
	}
	dlg.AddFilter(layoutFilter())
	dlg.SetDoOverwriteConfirmation(true)
	dlg.SetCurrentName("layout_" + time.Now().Format("2006-01-02") + ".yml")
	dlg.SetCurrentFolder(layoutFolder())
	response := dlg.Run()
	path := dlg.GetFilename()
	dlg.Destroy()
	if response != int(gtk.RESPONSE_ACCEPT) || path == "" {
		return
	}
	w.saveLayoutTo(path)
}

// layoutFolder is the folder layout files are chosen in to begin with: the layouts
// folder, made if it isn't there.
func layoutFolder() string {
	if err := os.MkdirAll(layoutDir(), 0o700); err == nil { //nolint:mnd // owner only
		return layoutDir()
	}
	home, _ := os.UserHomeDir()
	return home
}

// saveLayoutTo saves the open windows to a layout file.
func (w *Window) saveLayoutTo(path string) {
	windows, _ := w.app.describeWindows()
	if len(windows) == 0 {
		w.showInfo("Nothing to save", "No window has a session in it.")
		return
	}
	if err := writeLayout(path, windows); err != nil {
		w.app.log.Error("Could not save the layout", zap.String("path", path), zap.Error(err))
		w.showError("Could not save the layout", err.Error())
		return
	}
	w.flashStatus("Saved " + plural(len(windows), "window", "windows") + " to " + path)
}

// OpenSavedLayout opens the windows of the saved layout, beside those open.
func (w *Window) OpenSavedLayout() {
	if _, err := os.Stat(savedLayoutPath()); errors.Is(err, os.ErrNotExist) {
		w.showInfo("No layout saved yet", "Save Layout saves the open windows, to open again here.")
		return
	}
	w.openLayoutFrom(savedLayoutPath())
}

// OpenLayout opens the windows of a layout file the user chooses, beside those open. Their
// panes wait for their sessions as at a start.
func (w *Window) OpenLayout() {
	dlg, err := gtk.FileChooserNativeDialogNew("Open Layout", w.window, gtk.FILE_CHOOSER_ACTION_OPEN,
		"_Open", "_Cancel")
	if err != nil {
		return
	}
	dlg.AddFilter(layoutFilter())
	dlg.SetCurrentFolder(layoutFolder())
	response := dlg.Run()
	path := dlg.GetFilename()
	dlg.Destroy()
	if response != int(gtk.RESPONSE_ACCEPT) || path == "" {
		return
	}
	w.openLayoutFrom(path)
}

// openLayoutFrom opens the windows of a layout file beside those open. Their panes wait
// for their sessions as at a start.
func (w *Window) openLayoutFrom(path string) {
	windows, err := readLayout(path)
	if err != nil {
		w.showError("Could not open "+filepath.Base(path), err.Error())
		return
	}
	// The windows open a little down and right of where they were saved, so they're seen
	// opening even over the windows they were saved from.
	for i := range windows {
		windows[i].X += openedLayoutOffset
		windows[i].Y += openedLayoutOffset
	}
	w.app.restore = windows
	w.app.restoreWindows()
}
