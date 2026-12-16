package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/errors"
	"go.yaml.in/yaml/v4"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/askpass"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/gtkx"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
	"github.com/wrouesnel/tmux-tabbed-terminal/version"
)

// LocalHost is the name of the tmux server on this machine.
const LocalHost = "local"

// keySep separates the host and session ID in a session key. Neither contains it.
const keySep = "\x1f"

// sessionKey identifies a session across hosts: tmux session IDs are only unique on
// their own server.
func sessionKey(host, id string) string {
	return host + keySep + id
}

// keyCache keeps session and window keys by host and ID, so that polls, which look up
// every session's key several times a second, don't make them again each time.
type keyCache struct {
	m map[[2]string]string
}

// key returns the key of host's session or window id. The cache is emptied, to forget
// sessions gone, once it holds more than limit keys.
func (c *keyCache) key(host, id string, limit int) string {
	k := [2]string{host, id}
	if key, ok := c.m[k]; ok {
		return key
	}
	if c.m == nil {
		c.m = map[[2]string]string{}
	} else if len(c.m) > limit {
		clear(c.m)
	}
	key := sessionKey(host, id)
	c.m[k] = key
	return key
}

// splitKey returns the host and session ID of a key.
func splitKey(key string) (string, string) {
	host, id, _ := strings.Cut(key, keySep)
	return host, id
}

// HostConfig is a remote host whose tmux sessions are listed.
type HostConfig struct {
	// Destination is what ssh connects to: user@host, or a ~/.ssh/config alias.
	Destination string `yaml:"destination"`
	// SSHOptions are extra ssh arguments, such as ["-p", "2222"].
	SSHOptions []string `yaml:"ssh-options,omitempty"`
	// SocketName selects a tmux server on the host other than the default, as with -L.
	SocketName string `yaml:"socket-name,omitempty"`
	// Via is the listed host this one is reached through, by name: ssh runs there, with
	// that host's ssh configuration and keys. Empty means this machine.
	Via string `yaml:"via,omitempty"`
	// ForwardAgent forwards this machine's ssh agent through the origin, for when the
	// origin has no key of its own for the host.
	ForwardAgent bool `yaml:"forward-agent,omitempty"`
}

// Host is one tmux server, on this machine or reached over ssh, and its latest state.
type Host struct {
	Name   string
	Config HostConfig
	client *tmux.Client

	snapshot *tmux.Snapshot
	// err is why the last poll failed, or nil.
	err error
	// polled is set once a poll has finished, successfully or not.
	polled bool
	// hostKeyOffered is the error that last offered to trust the host's key, so that
	// polls failing the same way don't ask again.
	hostKeyOffered string
	// version is the server's tmux version, and features the terminal features clients
	// ask it for, once featuresKnown says the version has been read. version is "" if it
	// couldn't be.
	version       string
	features      []string
	featuresKnown bool
	// lastBuffer is the newest paste buffer seen, once buffersKnown says a snapshot has
	// been read, for copying new ones to the clipboard.
	lastBuffer   *tmux.Buffer
	buffersKnown bool

	kick   chan struct{}
	cancel context.CancelFunc

	// adopting is set while the resumable build's adopt-server switches the host's server
	// to itself, when the server mustn't be polled or attached to.
	adopting atomic.Bool
	// adoptWatchUntil is when, in Unix nanoseconds, the poller stops looking for
	// adopt-server at every poll, after the application started it.
	adoptWatchUntil atomic.Int64
	// rescueWatchUntil is when to stop looking for a session of rescued programs, after
	// adopt-server finished, and rescuedBefore whether there was one already.
	rescueWatchUntil time.Time
	rescuedBefore    bool

	// result is the poller's latest result, for the main loop to take: pending is set
	// while it's waiting. A result not taken yet is replaced by the next. It's handed over
	// this way, with one function to take it made once, to keep allocations down on long
	// runs: a closure queued for each poll was garbage several times a second.
	result struct {
		sync.Mutex
		snap    *tmux.Snapshot
		err     error
		pending bool
	}
}

func newHost(name string, cfg HostConfig, client *tmux.Client) *Host {
	return &Host{
		Name:     name,
		Config:   cfg,
		client:   client,
		snapshot: &tmux.Snapshot{},
		kick:     make(chan struct{}, 1),
	}
}

// Local reports whether the host is this machine.
func (h *Host) Local() bool { return h.Name == LocalHost }

// requestPoll asks the host's poller for a snapshot soon.
func (h *Host) requestPoll() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

// errNoOrigin is returned for a host whose origin host isn't listed.
var errNoOrigin = errors.New("origin host is not listed")

// newRemoteHost makes a remote host from its configuration. Its origin, if any, must
// already be listed: the host's ssh runs there.
func (a *App) newRemoteHost(cfg HostConfig) (*Host, error) {
	ssh := &tmux.SSH{
		Destination: cfg.Destination, Options: cfg.SSHOptions, ForwardAgent: cfg.ForwardAgent,
		AskpassEnv: a.askpassEnv,
	}
	ssh.SetConfigFile(a.sshConfigFile())
	ssh.NoConnectionSharing = noConnectionSharing()
	if a.useAgent() {
		ssh.Agents, ssh.AgentVersion = a.agents(), version.Version
	}
	if cfg.Via != "" && cfg.Via != LocalHost {
		via := a.host(cfg.Via)
		if via == nil {
			return nil, errors.Wrap(errNoOrigin, cfg.Via)
		}
		if !via.Local() {
			ssh.Via = via.client.SSH
		}
	}
	if ssh.Via == nil {
		// Only the first hop's ssh runs here: the others run on the host before them.
		ssh.Binary = systemSSH()
		// Its requests say which host they're for, so a password asked for can be
		// followed by an offer of a key.
		if len(ssh.AskpassEnv) > 0 {
			ssh.AskpassEnv = append(slices.Clone(ssh.AskpassEnv), askpass.HostEnv+"="+ssh.Name())
		}
	}
	client := tmux.NewClient()
	client.Timeout = commandTimeout
	client.SocketName = cfg.SocketName
	client.SSH = ssh
	return newHost(ssh.Name(), cfg, client), nil
}

// dependents returns the hosts reached through a host, directly or through others, in
// list order.
func (a *App) dependents(name string) []*Host {
	through := map[string]bool{name: true}
	result := []*Host{}
	// Hosts are listed after their origins, so one pass in order finds every depth.
	for _, h := range a.hosts {
		if h.Config.Via != "" && through[h.Config.Via] {
			through[h.Name] = true
			result = append(result, h)
		}
	}
	return result
}

// hostsFile is where hosts added in the UI are saved.
func hostsFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, version.Name, "hosts.yml")
}

// hostsDocument is the format of the hosts file.
type hostsDocument struct {
	Hosts []HostConfig `yaml:"hosts"`
}

// loadHosts reads the saved hosts. A missing file means none.
func loadHosts(path string) ([]HostConfig, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc hostsDocument
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, errors.Wrapf(err, "parsing %s", path)
	}
	return doc.Hosts, nil
}

// saveHosts writes the hosts file, replacing it atomically.
func saveHosts(path string, hosts []HostConfig) error {
	data, err := yaml.Marshal(hostsDocument{Hosts: hosts})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { //nolint:mnd // owner only
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:mnd // owner only
		return err
	}
	return os.Rename(tmp, path)
}

// runAsync runs fn on another goroutine with a command timeout and hands its result to
// then on the main loop. Remote commands go over the network, so nothing waits for them
// on the UI thread.
func runAsync[T any](a *App, fn func(ctx context.Context) (T, error), then func(T, error)) {
	go func() {
		ctx, cancel := a.commandContext()
		defer cancel()
		result, err := fn(ctx)
		gtkx.Invoke(func() { then(result, err) })
	}()
}

// pollHost reads a host's state at the poll interval, and when asked to, and hands it to
// the main loop. It stops when ctx is cancelled.
func (a *App) pollHost(ctx context.Context, h *Host) {
	ticker := time.NewTicker(a.cfg.Activity.PollInterval)
	defer ticker.Stop()
	// Polling keeps a tmux control client running, if it's wanted: end it with the
	// polling.
	h.client.SetControl(a.controlMode())
	defer h.client.Close()
	var last time.Time
	var lastErr string
	apply := func() {
		h.result.Lock()
		snap, err := h.result.snap, h.result.err
		h.result.snap, h.result.err, h.result.pending = nil, nil, false
		h.result.Unlock()
		a.applySnapshot(h, snap, err)
	}
	// wait holds polls asked for too soon after the last. It's one timer, reset each
	// time, rather than one made by time.After for each, to keep allocations down on
	// long runs.
	wait := time.NewTimer(time.Hour)
	wait.Stop()
	defer wait.Stop()

	for {
		// While adopt-server switches the server, it's left alone.
		if !a.adoptionUnderway(ctx, h, false) {
			if !a.poll(ctx, h, &lastErr, apply) {
				return
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-h.kick:
			if d := minKickInterval - time.Since(last); d > 0 {
				wait.Reset(d)
				select {
				case <-ctx.Done():
					return
				case <-wait.C:
				}
			}
		}
		last = time.Now()
	}
}
