// Package tmuxinstall installs the resumable build of tmux, whose server survives its own
// crash, on a host: from its package repository where the host's distribution has one,
// or else as a static binary in /usr/local/bin.
package tmuxinstall

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// Release is the release of the resumable build installed as a static binary.
const Release = "3.8-r3"

// Project is where the resumable build is published, and says how to install it by hand
// and take it out again.
const Project = "https://github.com/wrouesnel/tmux"

const (
	ppa  = "ppa:w-rouesnel/tmux-resumable"
	copr = "wrouesnel/tmux-resumable"
)

// signingKey is the key the static binaries' checksums are signed with,
// 2A128435A6FE8BD751AA578720959AB807096ADB, as a binary keyring for gpgv.
//
//go:embed signing-key.gpg
var signingKey []byte

// Method is how the resumable build is installed on a host.
type Method int

const (
	// Unsupported hosts can't have it installed: they aren't Linux on amd64 or arm64.
	Unsupported Method = iota
	// Apt installs the package from the PPA, on Ubuntu releases it's built for.
	Apt
	// Copr installs the package from COPR, on Fedora and Enterprise Linux releases it's
	// built for.
	Copr
	// Static installs the static binary in /usr/local/bin, ahead of the distribution's
	// tmux.
	Static
	// Adopt installs nothing: it switches the running server to the resumable build
	// already installed.
	Adopt
)

// ubuntuReleases and fedoraReleases are the releases the packages are built for, and
// elReleases the major versions of Enterprise Linux.
//
//nolint:gochecknoglobals // fixed lists
var (
	ubuntuReleases = []string{"noble", "resolute"}
	fedoraReleases = []string{"43", "44", "45"}
	elReleases     = []string{"8", "9", "10"}
)

// Host is what a host says of itself: its /etc/os-release, its system and machine, and
// whether it's root that logs in.
type Host struct {
	ID, IDLike, VersionID, Codename string
	System, Machine                 string
	Root                            bool
}

// probeScript prints what Host is made from.
const probeScript = `cat /etc/os-release 2>/dev/null; echo '` + probeSep + `'; uname -s; uname -m; id -u`

const probeSep = "---ttt-probe---"

// Runner runs a command on a host, writing its output to stdout.
type Runner func(ctx context.Context, stdin io.Reader, stdout io.Writer, argv ...string) error

// Probe asks a host what it is.
func Probe(ctx context.Context, run Runner) (Host, error) {
	var out bytes.Buffer
	if err := run(ctx, nil, &out, "sh", "-c", probeScript); err != nil {
		return Host{}, errors.Wrap(err, "asking the host what it runs")
	}
	return ParseProbe(out.String()), nil
}

// ParseProbe parses what probeScript prints.
func ParseProbe(out string) Host {
	release, rest, _ := strings.Cut(out, probeSep)
	var h Host
	for line := range strings.SplitSeq(release, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		if v, err := strconv.Unquote(value); err == nil {
			value = v
		} else {
			value = strings.Trim(value, `'`)
		}
		switch key {
		case "ID":
			h.ID = value
		case "ID_LIKE":
			h.IDLike = value
		case "VERSION_ID":
			h.VersionID = value
		case "VERSION_CODENAME":
			h.Codename = value
		}
	}
	fields := strings.Fields(rest)
	if len(fields) == 3 { //nolint:mnd // system, machine, uid
		h.System, h.Machine, h.Root = fields[0], fields[1], fields[2] == "0"
	}
	return h
}

// like reports whether the host's distribution is id or derives from it.
func (h Host) like(id string) bool {
	return h.ID == id || slices.Contains(strings.Fields(h.IDLike), id)
}

// arch is the host's architecture as the static binaries name it, or "".
func (h Host) arch() string {
	switch h.Machine {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return ""
}

// Plan is how the resumable build is to be installed on a host.
type Plan struct {
	Method Method
	// Source says where it comes from, in a few words.
	Source string
	// Commands are what's run, as shown to the user.
	Commands []string
	// Script runs them, as a POSIX shell script.
	Script string

	steps []step
	// done and note are said once the script succeeds.
	done, note string
	// adopts is set when the script runs adopt-server.
	adopts bool
}

// Adopts reports whether the plan switches the running server with adopt-server.
func (p Plan) Adopts() bool { return p.adopts }

// Choose works out how to install the resumable build on a host: its package, where
// there's one for its distribution, or else the static binary.
func Choose(h Host) Plan {
	sudo := "sudo "
	if h.Root {
		sudo = ""
	}
	major, _, _ := strings.Cut(h.VersionID, ".")
	switch {
	case h.System != "Linux" || h.arch() == "":
		return Plan{Method: Unsupported}
	case h.ID == "ubuntu" && slices.Contains(ubuntuReleases, h.Codename):
		cmds := []string{
			"command -v add-apt-repository >/dev/null || " + sudo + "apt-get install -y software-properties-common",
			sudo + "add-apt-repository -y " + ppa,
			sudo + "apt-get install -y tmux",
		}
		return newPlan(Apt, "the PPA "+ppa, steps(cmds...))
	case h.ID == "fedora" && slices.Contains(fedoraReleases, major),
		h.ID != "fedora" && (h.like("rhel") || h.like("centos")) && slices.Contains(elReleases, major):
		cmds := []string{
			sudo + "dnf install -y dnf-plugins-core",
			sudo + "dnf copr enable -y " + copr,
			"if rpm -q tmux >/dev/null; then " + sudo + "dnf upgrade -y tmux; else " + sudo + "dnf install -y tmux; fi",
		}
		return newPlan(Copr, "the COPR repository "+copr, steps(cmds...))
	}
	return staticPlan(h.arch(), sudo)
}

// step is a command of a plan, and how it's shown: as it is, if show is "", or not at
// all, if show is "-".
type step struct{ run, show string }

// steps makes steps of commands shown as they are.
func steps(cmds ...string) []step {
	out := make([]step, len(cmds))
	for i, c := range cmds {
		out[i] = step{run: c}
	}
	return out
}

// newPlan makes a plan of steps, ending with checking tmux is now the resumable build.
func newPlan(method Method, source string, s []step) Plan {
	s = append(s, step{checkCommand, "check tmux is now the resumable build"})
	return Plan{Method: method, Source: source, done: "The resumable build of tmux is installed.", note: installedNote}.
		withSteps(s)
}

// withSteps returns the plan with steps, as its script and commands.
func (p Plan) withSteps(s []step) Plan {
	p.steps, p.Script, p.Commands = s, script(s), nil
	for _, st := range s {
		switch st.show {
		case "-":
		case "":
			p.Commands = append(p.Commands, st.run)
		default:
			p.Commands = append(p.Commands, st.show)
		}
	}
	return p
}

// WithAdopt returns an install plan that then makes the running tmux server, which
// tmuxArgv runs commands against, the resumable build, with adopt-server, keeping its
// sessions and the programs running in them.
func WithAdopt(p Plan, tmuxArgv []string) Plan {
	p = p.withSteps(append(slices.Clone(p.steps), adoptStep(tmuxArgv, "tmux", false)))
	p.note, p.adopts = adoptedNote, true
	return p
}

// AdoptPlan makes the running tmux server, which tmuxArgv runs commands against, the
// resumable build, with adopt-server, where the resumable build is installed already.
func AdoptPlan(tmuxArgv []string) Plan {
	p := Plan{Method: Adopt, Source: "the resumable build of tmux installed here"}.
		withSteps([]step{adoptStep(tmuxArgv, "", true)})
	p.done = "This tmux server is now the resumable build: its sessions survive a crash."
	p.adopts = true
	return p
}

// adoptStep runs adopt-server with tmuxArgv, but with binary in place of its first word
// unless that's "". Should it stop partway, once the old server's stopped, it starts
// the server again, which takes up the sessions it saved. Should it refuse, changing
// nothing, the step fails if must is set.
func adoptStep(tmuxArgv []string, binary string, must bool) step {
	argv := slices.Clone(tmuxArgv)
	if binary != "" {
		argv[0] = binary
	}
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = quote(a)
	}
	t := strings.Join(quoted, " ")
	refused := ""
	if must {
		refused = " exit 1;"
	}
	return step{
		"rc=0; " + t + " adopt-server || rc=$?; case $rc in " +
			"0) ;; " +
			`1) echo "The running tmux server wasn't switched, and goes on as it was: see above for why." >&2;` + refused + ` ;; ` +
			`*) echo "Switching stopped partway: starting the server again, which takes up its sessions." >&2; ` +
			t + " start-server; exit 1 ;; esac",
		"switch the running tmux server to the resumable build, keeping its sessions running: " + t + " adopt-server",
	}
}

// staticPlan downloads the static binary for arch, checks it against its signed
// checksums, and installs it in /usr/local/bin.
func staticPlan(arch, sudo string) Plan {
	base := Project + "/releases/download/" + Release
	file := "tmux-" + Release + "-linux-" + arch + ".gz"
	return newPlan(Static, "the signed static binary of tmux "+Release+", installed in /usr/local/bin", []step{
		{`d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT && cd "$d"`, "-"},
		{`fetch() { if command -v curl >/dev/null; then curl -fsSL -o "$1" "` + base + `/$1"; ` +
			`elif command -v wget >/dev/null; then wget -q -O "$1" "` + base + `/$1"; ` +
			`else echo "This needs curl or wget to download tmux." >&2; return 1; fi; }`, "-"},
		{"fetch SHA256SUMS && fetch SHA256SUMS.asc && fetch " + file,
			"download " + file + ", SHA256SUMS and SHA256SUMS.asc from " + base},
		{"echo " + base64.StdEncoding.EncodeToString(signingKey) + ` | base64 -d > "$d/key.gpg"`, "-"},
		{`if command -v gpgv >/dev/null; then gpgv --homedir "$d" --keyring "$d/key.gpg" SHA256SUMS.asc SHA256SUMS; ` +
			`elif command -v sqv >/dev/null; then sqv --keyring "$d/key.gpg" SHA256SUMS.asc SHA256SUMS; ` +
			`else echo "This needs gpgv or sqv to check the download's signature." >&2; exit 1; fi`,
			"check SHA256SUMS is signed by 2A128435A6FE8BD751AA578720959AB807096ADB, with gpgv or sqv"},
		{"sha256sum --check --ignore-missing SHA256SUMS", ""},
		{"gunzip " + file, ""},
		{sudo + "install -m 755 " + strings.TrimSuffix(file, ".gz") + " /usr/local/bin/tmux", ""},
		// The packages ship this, so systemd-tmpfiles doesn't age the servers' sockets out
		// of a /tmp that persists. A file already there is the host's own, and kept.
		{"[ -e /etc/tmpfiles.d/tmux.conf ] || { " + sudo + "mkdir -p /etc/tmpfiles.d && " +
			"echo 'x /tmp/tmux-*' | " + sudo + "tee /etc/tmpfiles.d/tmux.conf >/dev/null; }",
			"keep tmux's sockets from being cleaned out of /tmp, in /etc/tmpfiles.d/tmux.conf"},
	})
}

// checkCommand starts a tmux server of its own, from the tmux now first in PATH, and
// fails unless it's the resumable build.
const checkCommand = `t=$(mktemp -d); v=$(tmux -S "$t/check" -f /dev/null new-session -d 'sleep 30' \; ` +
	`display-message -p '#{resumable_version}'); tmux -S "$t/check" kill-server; rm -rf "$t"; ` +
	`if [ -z "$v" ]; then echo "The tmux in PATH, $(command -v tmux), isn't the resumable build." >&2; exit 1; fi; ` +
	`echo "$(command -v tmux) is the resumable build of tmux, $v."`

// script runs steps in turn, showing each first, and stops at the first to fail.
func script(s []step) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	for _, st := range s {
		show := st.show
		if show == "" {
			show = st.run
		}
		if show != "-" {
			b.WriteString("printf '\\n\\033[1m$ %s\\033[0m\\n' " + quote(show) + "\n")
		}
		b.WriteString(st.run + "\n")
	}
	return b.String()
}

// quote quotes s for the shell.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Argv is the command that runs a plan's script in a terminal: it says how it went, and
// waits for Enter before the terminal closes. The script goes encoded, as one line of
// letters, so nothing on the way changes it.
func Argv(p Plan) []string {
	// The script runs in a shell of its own: in the condition of an if, set -e would be
	// ignored.
	wrapped := `if sh -c "$(echo ` + base64.StdEncoding.EncodeToString([]byte(p.Script)) + ` | base64 -d)"` + "\n" +
		"then printf '\\n\\033[1;32m%s\\033[0m\\n' " + quote(p.done) + "\n" +
		"printf '%s\\n' " + quote(p.note) + "\n" +
		"else printf '\\n\\033[1;31mIt failed.\\033[0m See above for why.\\n'\nfi\n" +
		"printf '\\nPress Enter to close. '\nread _ || true\n"
	return []string{"sh", "-c", `eval "$(echo ` + base64.StdEncoding.EncodeToString([]byte(wrapped)) + ` | base64 -d)"`}
}

// adoptedNote says what installing changes, once the running server's switched too.
const adoptedNote = "tmux servers started from now on survive a crash too."

// installedNote says what installing changes.
const installedNote = "The tmux server already running here is the old one: its sessions go on, " +
	"but still end if it crashes. tmux servers started from now on survive a crash. " +
	"To switch this one, end its sessions or run tmux kill-server, then start tmux again."
