package tmux

import (
	"context"
	"strconv"
	"strings"
)

// Resumable says whether a tmux server survives its own crash: whether it's the
// crash-resumable build of tmux, whose panes are kept by processes of their own while
// the server saves its state, so a server started after a crash takes them up again.
type Resumable struct {
	// Build is set when the server is the resumable build, and Version is that build's
	// version, such as "3.8-r1".
	Build   bool
	Version string
	// Active is set when its panes are kept and its state saved, so a crash of this
	// server is survived. The build can have it turned off.
	Active bool
}

// resumableCommand asks whether the server is resumable. Other servers print "|", as
// formats they don't know are empty.
//
//nolint:gochecknoglobals // a fixed command
var resumableCommand = [][]string{{"display-message", "-p", "#{server_resumable}|#{resumable_version}"}}

// ParseResumable parses what resumableCommand prints.
func ParseResumable(out string) Resumable {
	active, version, _ := strings.Cut(strings.TrimSpace(out), "|")
	version = strings.TrimSpace(version)
	return Resumable{Build: version != "", Version: version, Active: strings.TrimSpace(active) == "1"}
}

// ServerResumable asks the server whether it survives its own crash, through the
// running control client if there is one.
func (c *Client) ServerResumable(ctx context.Context) (Resumable, error) {
	var out string
	err := errControlClosed
	if cc := c.runningControl(); cc != nil {
		out, err = cc.run(ctx, resumableCommand, c.Timeout, nil)
	}
	if err != nil {
		out, err = c.run(ctx, resumableCommand[0]...)
	}
	if err != nil {
		return Resumable{}, err
	}
	return ParseResumable(out), nil
}

// StartServer starts the server, if it isn't running. The resumable build takes up the
// sessions it saved, if it ended without being killed, as in a crash. Another server
// with no sessions exits again at once.
func (c *Client) StartServer(ctx context.Context) error {
	_, err := c.run(ctx, "start-server")
	return err
}

// NewCommandSession creates a detached session running argv, named name, or a name tmux
// picks if one by that name is already running, and returns its ID.
func (c *Client) NewCommandSession(ctx context.Context, name string, argv []string) (string, error) {
	run := func(named bool) (string, error) {
		args := []string{"new-session", "-d", "-P", "-F", "#{session_id}"}
		if named {
			args = append(args, "-s", name)
		}
		return c.run(ctx, append(args, argv...)...)
	}
	out, err := run(name != "")
	if err != nil && name != "" && strings.Contains(err.Error(), "duplicate session") {
		out, err = run(false)
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Adoption says whether the installed tmux can make the server resumable in place, with
// adopt-server, keeping its sessions and the programs running in them.
type Adoption struct {
	// OK is set when it can, with the server's sessions and panes.
	OK              bool
	Sessions, Panes int
	// Helper is set when it needs a privileged helper, which sudo runs, asking for a
	// password, as where only root can take another process's files.
	Helper bool
	// Lossy is set for servers before tmux 3.4, which can't be paused: output written
	// while it's moved can be lost.
	Lossy bool
	// Code and Message say why it can't, when the installed tmux has adopt-server, such
	// as "kernel-too-old". Both are empty when it hasn't.
	Code, Message string
	// Version is the installed build's version, such as "3.8-r3", which 3.8-r3 and later
	// say after "ok", or "" where it isn't said.
	Version string
}

// SafeAdoptRevision is the first revision of the resumable build whose adopt-server keeps
// every program running if something fails partway, and can switch servers with many
// panes. 3.8-r2's backed out of switching a server with more than about 25 panes, and
// lost every program if the old server died partway.
const SafeAdoptRevision = 3

// ResumableRevision returns the revision of a resumable build's version, such as 3 for
// "3.8-r3", or 0 if it has none.
func ResumableRevision(version string) int {
	i := strings.LastIndex(version, "-r")
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(version[i+2:])
	if err != nil {
		return 0
	}
	return n
}

// ParseAdoption parses what adopt-server -n prints: "ok <sessions> <panes> <direct|helper>
// <exact|lossy> [version]" or "error <code> <message>".
func ParseAdoption(out string) Adoption {
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	f := strings.Fields(line)
	switch {
	case len(f) >= 5 && f[0] == "ok": //nolint:mnd // ok and four words
		var a Adoption
		var err1, err2 error
		a.Sessions, err1 = strconv.Atoi(f[1])
		a.Panes, err2 = strconv.Atoi(f[2])
		if err1 != nil || err2 != nil {
			return Adoption{}
		}
		a.OK, a.Helper, a.Lossy = true, f[3] == "helper", f[4] == "lossy"
		if len(f) >= 6 { //nolint:mnd // and the version
			a.Version = f[5]
		}
		return a
	case len(f) >= 2 && f[0] == "error":
		return Adoption{Code: f[1], Message: strings.Join(f[2:], " ")}
	}
	return Adoption{}
}

// CheckAdoption asks the installed tmux, with adopt-server -n, whether it can make the
// server resumable in place. Its exit status is ignored, as it says why it can't.
func (c *Client) CheckAdoption(ctx context.Context) (Adoption, error) {
	inner := append([]string{"sh", "-c", `"$0" "$@" 2>/dev/null || :`}, c.PathArgv("adopt-server", "-n")...)
	out, err := c.runArgv(ctx, nil, inner, []string{"adopt-server", "-n"})
	if err != nil {
		return Adoption{}, err
	}
	return ParseAdoption(out), nil
}

// adoptingScript reports whether the resumable build's adopt-server is switching the server
// on a socket, which it marks with the file <socket>.d/adopting until it's done: "1" if
// so, "0" if not. Its arguments are the socket's path, if set, and name. It doesn't ask
// the server, which mustn't be bothered meanwhile.
const adoptingScript = `s=$1; [ -n "$s" ] || s="${TMUX_TMPDIR:-/tmp}/tmux-$(id -u)/${2:-default}"; ` +
	`if [ -e "$s.d/adopting" ]; then echo 1; else echo 0; fi`

// Adopting reports whether the resumable build's adopt-server is switching the server to
// itself. Meanwhile, the server mustn't be asked anything or attached to: once it's done,
// the resumable server has the same socket, sessions and IDs.
func (c *Client) Adopting(ctx context.Context) (bool, error) {
	out, err := c.runArgv(ctx, nil, []string{"sh", "-c", adoptingScript, "sh", c.SocketPath, c.SocketName},
		[]string{"adopting"})
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "1", nil
}
