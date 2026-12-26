package ui

import (
	"context"
	"path"
	"unicode/utf8"

	"github.com/gotk3/gotk3/gdk"
	"github.com/gotk3/gotk3/gtk"
	"github.com/pkg/errors"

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
// application without saving it first: an image as its picture, and a markdown, HTML or
// other text file as its text. It's handed to the desktop's clipboard manager too, if
// there is one, so it can still be pasted once ttt's closed.
func (w *Window) copyFile(host, file string) {
	h := w.app.host(host)
	if h == nil || file == "" {
		return
	}
	name := path.Base(file)
	runAsync(w.app, func(ctx context.Context) (copied, error) {
		data, err := readHostFile(ctx, h, file)
		if err != nil {
			return copied{}, err
		}
		return readForClipboard(file, data)
	}, func(c copied, err error) {
		if err != nil {
			w.flashStatus("Couldn't copy " + name + ": " + err.Error())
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
		w.flashStatus("Copied " + name)
	})
}
