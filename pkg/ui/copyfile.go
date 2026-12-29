package ui

import (
	"context"
	"path"
	"unicode/utf8"

	"github.com/gotk3/gotk3/gdk"
	"github.com/gotk3/gotk3/gtk"
	"github.com/pkg/errors"
	"go.uber.org/zap"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/gtkx"
)

// copyImageMax is the largest an image is copied to the clipboard, in pixels each way;
// bigger ones are scaled down to fit.
const copyImageMax = 16384

// copied is a file read for the clipboard: an image, or text.
type copied struct {
	image *gdk.Pixbuf
	text  string
}

// readForClipboard makes what's copied of a file's contents: its picture, for an image,
// or its text, for any other file that's text.
func readForClipboard(file string, data []byte) (copied, error) {
	if isImagePath(file) {
		pb, err := gtkx.PixbufFit(data, copyImageMax, copyImageMax)
		return copied{image: pb}, err
	}
	if !utf8.Valid(data) {
		return copied{}, errors.New("it isn't an image or text")
	}
	return copied{text: string(data)}, nil
}

// copyLabel is the label of the menu item that copies a file to the clipboard.
func copyLabel(file string) string {
	if isImagePath(file) {
		return "Copy Image"
	}
	return "Copy Contents"
}

// copyFile puts a file on a host on the desktop clipboard, to paste into another
// application without saving it first, and says so in the window's status.
func (w *Window) copyFile(host, file string) {
	w.app.copyFile(w.app.host(host), file, w.flashStatus)
}

// copyFile puts a file on a host on the desktop clipboard: an image as its picture, and a
// markdown, HTML or other text file as its text. It's handed to the desktop's clipboard
// manager too, if there is one, so it can still be pasted once ttt's closed. say, if set,
// is told what happened.
func (a *App) copyFile(h *Host, file string, say func(string)) {
	if h == nil || file == "" {
		return
	}
	if say == nil {
		say = func(string) {}
	}
	name := path.Base(file)
	runAsync(a, func(ctx context.Context) (copied, error) {
		data, err := readHostFile(ctx, h, file)
		if err != nil {
			return copied{}, err
		}
		return readForClipboard(file, data)
	}, func(c copied, err error) {
		if err != nil {
			a.log.Info("Could not copy a file to the clipboard", zap.String("host", h.Name), zap.String("file", file), zap.Error(err))
			say("Couldn't copy " + name + ": " + err.Error())
			return
		}
		clip, err := gtk.ClipboardGet(gdk.SELECTION_CLIPBOARD)
		if err != nil {
			return
		}
		if c.image != nil {
			clip.SetImage(c.image)
		} else {
			clip.SetText(c.text)
		}
		clip.Store()
		say("Copied " + name)
	})
}
