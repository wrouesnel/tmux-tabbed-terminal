//go:build !windows && !nativeterm

package vte

import (
	"os"
	"sync"

	"github.com/gotk3/gotk3/glib"
	"github.com/pkg/errors"
	"golang.org/x/sys/unix"
)

// VTE shows only a program on a pty of its own, so StartPty gives it a new pty and links
// that to the program's: what the program writes is written to the tty, and what VTE
// sends, as typing, is read from the tty and written to the program. The tty is raw, so
// the bytes pass through unchanged, and the terminal's size is passed on as it changes.

// StartPty attaches the terminal to a program already running on p, such as one on
// another host, closing any it was running on, and tells it the terminal's size. It
// returns p's terminal device. Closing p ends the link, as the program exiting does.
func (t *Terminal) StartPty(p Pty) (string, error) {
	t.closeLink()
	slave, _, err := t.newPty()
	if err != nil {
		return "", err
	}
	if err := makeRaw(int(slave.Fd())); err != nil {
		_ = slave.Close()
		return "", errors.Wrap(err, "making the pty raw")
	}
	l := &ptyLink{p: p, slave: slave, resize: make(chan struct{}, 1)}
	t.link = l
	t.watchSize()
	t.syncSize()
	go l.output()
	go l.input()
	go l.resizes()
	return p.Name(), nil
}

// ptyLink carries a VTE pty to a program on another pty.
type ptyLink struct {
	p     Pty
	slave *os.File

	mu         sync.Mutex
	cols, rows int
	closed     bool
	resize     chan struct{}
}

// output writes what the program writes to the tty, until the program ends, then closes the
// link. It reads all the program writes, as Pty's Wait may need.
func (l *ptyLink) output() {
	buf := make([]byte, 32*1024) //nolint:mnd // a read's worth
	writing := true
	for {
		n, err := l.p.Read(buf)
		if n > 0 && writing {
			if _, werr := l.slave.Write(buf[:n]); werr != nil {
				// The terminal has moved on to another pty: hang the program up.
				writing = false
				_ = l.p.Close()
			}
		}
		if err != nil {
			l.close()
			return
		}
	}
}

// input writes what VTE sends to the program, until the tty closes.
func (l *ptyLink) input() {
	buf := make([]byte, 4*1024) //nolint:mnd // a read's worth
	for {
		n, err := l.slave.Read(buf)
		if n > 0 {
			if _, werr := l.p.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// resizes tells the program the terminal's size as it changes, in order, off the main loop.
func (l *ptyLink) resizes() {
	for range l.resize {
		l.mu.Lock()
		cols, rows, closed := l.cols, l.rows, l.closed
		l.mu.Unlock()
		if closed {
			return
		}
		_ = l.p.Resize(cols, rows)
	}
}

// setSize records the terminal's size, and has it passed on if it changed.
func (l *ptyLink) setSize(cols, rows int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || (cols == l.cols && rows == l.rows) {
		return
	}
	l.cols, l.rows = cols, rows
	select {
	case l.resize <- struct{}{}:
	default:
	}
}

// close ends the link: closing the tty stops the input, and the program is hung up.
func (l *ptyLink) close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	close(l.resize)
	l.mu.Unlock()
	_ = l.slave.Close()
	_ = l.p.Close()
}

// closeLink hangs up the program the terminal was showing on another pty, if any.
func (t *Terminal) closeLink() {
	if t.link != nil {
		t.link.close()
		t.link = nil
	}
}

// watchSize passes the terminal's size on to the linked program whenever it may change.
func (t *Terminal) watchSize() {
	if t.sizeWatched {
		return
	}
	t.sizeWatched = true
	// VTE sets its pty's size as it is allocated its own, and when its font changes.
	t.ConnectAfter("size-allocate", t.syncSize)
	t.ConnectAfter("char-size-changed", func() { glib.IdleAdd(t.syncSize) })
}

// syncSize passes the terminal's size on to the linked program.
func (t *Terminal) syncSize() {
	if t.link == nil {
		return
	}
	cols, rows := t.Size()
	if cols > 0 && rows > 0 {
		t.link.setSize(cols, rows)
	}
}

// makeRaw puts a tty in raw mode, as cfmakeraw does.
func makeRaw(fd int) error {
	tio, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	tio.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR |
		unix.ICRNL | unix.IXON
	tio.Oflag &^= unix.OPOST
	tio.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	tio.Cflag &^= unix.CSIZE | unix.PARENB
	tio.Cflag |= unix.CS8
	tio.Cc[unix.VMIN] = 1
	tio.Cc[unix.VTIME] = 0
	return unix.IoctlSetTermios(fd, unix.TCSETS, tio)
}
