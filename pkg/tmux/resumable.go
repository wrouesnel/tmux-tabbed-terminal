package tmux

import (
	"context"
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
