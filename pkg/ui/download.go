package ui

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gotk3/gotk3/gdk"
	"github.com/gotk3/gotk3/glib"
	"github.com/gotk3/gotk3/gtk"
	"github.com/gotk3/gotk3/pango"
	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/gtkx"
)

// downloadBarTimeout is how long the toast telling of a finished download stays.
const downloadBarTimeout = 15 * time.Second

// toastMargin is the space below the download toast, which keeps tmux's status line in
// view, and toastMaxChars the most of its message it shows.
const (
	toastMargin   = 36
	toastMaxChars = 60
)

// Responses of the download toast's buttons.
const (
	responseOpen gtk.ResponseType = iota + 1
	responseShowFolder
)

// downloadsDir is where downloads go: the desktop's Downloads folder, or ~/Downloads.
func downloadsDir() string {
	if dir, err := glib.GetUserSpecialDir(glib.USER_DIRECTORY_DOWNLOAD); err == nil && dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, "Downloads")
}

// freePath returns a path in dir for a file called name which no file has yet: name, or
// name with " (2)", " (3)" and so on before its extension.
func freePath(dir, name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	p := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
}

// downloadName is the name a downloaded file is saved under: the last element of its
// path on the host, which can't be a separator or a relative directory.
func downloadName(remotePath string) string {
	name := path.Base(remotePath)
	if name == "." || name == ".." || name == "/" || name == "" {
		return "download"
	}
	return name
}

// downloadLink copies the file a link on another host names into the Downloads folder,
// through the host's ssh connection, and says so in the download toast. Only regular files
// are copied.
func (w *Window) downloadLink(l link) {
	if l.downloadable() {
		w.saveFileTo(l.host, l.file, "")
	}
}

// downloadLinkAs asks where to save the file a link on another host names, starting in
// the Downloads folder with its name, and downloads it there.
func (w *Window) downloadLinkAs(l link) {
	if l.downloadable() {
		w.saveFileAs(l.host, l.file)
	}
}

// saveFile saves a file on a host into the Downloads folder: downloaded from another
// host, or copied from this one.
func (w *Window) saveFile(host, file string) {
	w.saveFileTo(host, file, "")
}

// saveFileAs asks where to save a file on a host, starting in the Downloads folder with
// its name, and saves it there.
func (w *Window) saveFileAs(host, file string) {
	if host == "" || file == "" {
		return
	}
	dlg, err := gtk.FileChooserNativeDialogNew("Save As", w.window, gtk.FILE_CHOOSER_ACTION_SAVE,
		"_Save", "_Cancel")
	if err != nil {
		return
	}
	dlg.SetDoOverwriteConfirmation(true)
	dlg.SetCurrentName(downloadName(file))
	dir := downloadsDir()
	if !isDir(dir) {
		dir, _ = os.UserHomeDir()
	}
	dlg.SetCurrentFolder(dir)
	response := dlg.Run()
	dest := dlg.GetFilename()
	dlg.Destroy()
	if response != int(gtk.RESPONSE_ACCEPT) || dest == "" {
		return
	}
	w.saveFileTo(host, file, dest)
}

// copyLocalFile copies a regular file here to w, telling size its size first.
func copyLocalFile(ctx context.Context, w io.Writer, name string, size func(int64)) error {
	f, err := os.Open(name) //nolint:gosec // a file the user chose to save
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	size(fi.Size())
	_, err = io.Copy(w, readerContext{ctx, f})
	return err
}

// readerContext reads from r until ctx is done.
type readerContext struct {
	ctx context.Context //nolint:containedctx // a reader for one copy
	r   io.Reader
}

func (r readerContext) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// saveFileTo saves a file on a host to dest, replacing what's there, or into the
// Downloads folder under a name no file has yet if dest is empty. A file on another host
// is downloaded through its ssh connection; one here is copied. Only regular files are
// saved.
func (w *Window) saveFileTo(host, file, dest string) {
	if host == "" || file == "" {
		return
	}
	copyFile := copyLocalFile
	if host != LocalHost {
		h := w.app.host(host)
		if h == nil || h.client.SSH == nil {
			return
		}
		copyFile = h.client.SSH.CopyFileSized
	}
	name, dir := downloadName(file), downloadsDir()
	if dest != "" {
		name, dir = filepath.Base(dest), filepath.Dir(dest)
	}
	log := w.app.log.With(zap.String("host", host), zap.String("file", file))

	// Downloads can take longer than other commands, so they run until the application
	// stops, or they're cancelled, rather than for the usual command timeout.
	ctx, cancel := context.WithCancel(w.app.ctx)
	d := newDownload(name, host, cancel)
	list := w.app.downloadList
	list.add(d)
	go func() {
		saved, err := func() (string, error) {
			if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:mnd // owner only
				return "", err
			}
			// The file is written under a hidden name, and renamed once it's complete.
			tmp, err := os.CreateTemp(dir, "."+name+".*.part")
			if err != nil {
				return "", err
			}
			defer os.Remove(tmp.Name())
			copyErr := copyFile(ctx, countingWriter{w: tmp, n: &d.received}, file, d.total.Store)
			if err := tmp.Close(); copyErr == nil {
				copyErr = err
			}
			if copyErr != nil {
				return "", copyErr
			}
			to := dest
			if to == "" {
				to = freePath(dir, name)
			}
			return to, os.Rename(tmp.Name(), to)
		}()
		glib.IdleAdd(func() {
			cancel()
			defer list.changed()
			switch {
			case d.cancelled:
				d.state = downloadCancelled
				log.Info("Download cancelled")
			case err != nil:
				d.state, d.err = downloadFailed, err
				log.Error("Could not download", zap.Error(err))
				w.showError("Could not download "+name, err.Error())
			default:
				d.state, d.path = downloadDone, saved
				log.Info("Downloaded", zap.String("to", saved))
				w.downloads.show(saved)
			}
		})
	}()
}

// downloadBar is a toast telling of the last finished download, with buttons to open it
// or its folder. It hides itself after a while.
type downloadBar struct {
	w     *Window
	bar   *gtk.InfoBar
	label *gtk.Label
	// buttons open the file, and show its folder: a download's, not an upload's.
	buttons []*gtk.Button
	path    string
	timer   glib.SourceHandle
}

func newDownloadBar(w *Window) *downloadBar {
	d := &downloadBar{w: w}
	d.bar, _ = gtk.InfoBarNew()
	d.bar.SetMessageType(gtk.MESSAGE_INFO)
	d.bar.SetShowCloseButton(true)
	for _, b := range []struct {
		label    string
		response gtk.ResponseType
	}{{"_Open", responseOpen}, {"Show in _Folder", responseShowFolder}} {
		button, _ := gtk.ButtonNewWithMnemonic(b.label)
		d.bar.AddActionWidget(button, b.response)
		d.buttons = append(d.buttons, button)
	}
	d.label, _ = gtk.LabelNew("")
	d.label.SetEllipsize(pango.ELLIPSIZE_END)
	d.label.SetXAlign(0)
	if area, err := d.bar.GetContentArea(); err == nil {
		area.PackStart(d.label, true, true, 0)
	}
	d.bar.SetNoShowAll(true)
	// A toast at the bottom, clear of tmux's status line, rather than a bar across the
	// top, where links usually are.
	d.bar.SetHAlign(gtk.ALIGN_CENTER)
	d.bar.SetVAlign(gtk.ALIGN_END)
	d.bar.SetMarginBottom(toastMargin)
	d.label.SetMaxWidthChars(toastMaxChars)
	d.bar.Connect("response", func(_ *gtk.InfoBar, response int) {
		switch gtk.ResponseType(response) {
		case responseOpen:
			w.openLink((&url.URL{Scheme: "file", Path: filepath.ToSlash(d.path)}).String())
		case responseShowFolder:
			d.showFolder()
		}
		d.hide()
	})
	return d
}

// show tells of a file just downloaded to path.
func (d *downloadBar) show(path string) {
	d.path = path
	d.showMessage("Downloaded "+filepath.Base(path)+" to "+filepath.Dir(path), path, true)
}

// showMessage shows text, with tip as its tooltip, and the buttons for a download if
// withButtons is set.
func (d *downloadBar) showMessage(text, tip string, withButtons bool) {
	d.label.SetText(text)
	d.label.SetTooltipText(tip)
	for _, b := range d.buttons {
		b.SetVisible(withButtons)
	}
	d.label.Show()
	d.bar.Show()
	if d.timer != 0 {
		glib.SourceRemove(d.timer)
	}
	d.timer = glib.TimeoutAdd(uint(downloadBarTimeout.Milliseconds()), func() bool {
		d.timer = 0
		d.hide()
		return false
	})
}

func (d *downloadBar) hide() {
	if d.timer != 0 {
		glib.SourceRemove(d.timer)
		d.timer = 0
	}
	d.bar.Hide()
}

// showFolder opens the folder of the downloaded file in the file manager.
func (d *downloadBar) showFolder() {
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Dir(d.path))}).String()
	if err := gtkx.ShowURI(&d.w.window.Window, uri); err != nil {
		d.w.showError("Could not open the folder", err.Error())
	}
}

// addSaveItems adds the items that save a file on a host to a menu: into the Downloads
// folder, to a place asked for, and to the clipboard. chosen, if set, is called first
// when one's chosen.
func (w *Window) addSaveItems(shell *gtk.MenuShell, host, file string, chosen func()) {
	for _, item := range []struct {
		label string
		save  func(host, file string)
	}{{"Save", w.saveFile}, {"Save As…", w.saveFileAs}, {copyLabel(file), w.copyFile}} {
		mi, err := gtk.MenuItemNewWithLabel(item.label)
		if err != nil {
			continue
		}
		save := item.save
		mi.Connect("activate", func() {
			if chosen != nil {
				chosen()
			}
			save(host, file)
		})
		mi.Show()
		shell.Append(mi)
	}
}

// popupSaveMenu opens a menu at the pointer, for a click, of the items that save or copy a
// file on a host.
func (w *Window) popupSaveMenu(ev *gdk.Event, host, file string, chosen func()) {
	menu, err := gtk.MenuNew()
	if err != nil {
		return
	}
	w.addSaveItems(&menu.MenuShell, host, file, chosen)
	// The menu's item is activated after it's deactivated, so it goes once that's done.
	menu.Connect("deactivate", func() { glib.IdleAdd(menu.Destroy) })
	menu.PopupAtPointer(ev)
}
